package gitprovider

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"mcpshka/internal/failure"
)

var releaseTagPattern = regexp.MustCompile(`^v?(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
var releaseCommitPattern = regexp.MustCompile(`^[a-f0-9]{40}$`)

type ReleaseInfo struct {
	State       string `json:"state"`
	Tag         string `json:"tag"`
	Commit      string `json:"commit,omitempty"`
	Title       string `json:"title,omitempty"`
	URL         string `json:"url,omitempty"`
	Immutable   bool   `json:"immutable"`
	ContentHash string `json:"content_hash,omitempty"`
}

type ReleaseInput struct {
	Tag    string
	Commit string
	Title  string
	Notes  string
}

func (in ReleaseInput) Validate() error {
	if !validReleaseTag(in.Tag) || !validReleaseCommit(in.Commit) {
		return errors.New("release requires a stable version tag and an exact 40-character commit")
	}
	if len(in.Title) < 1 || len(in.Title) > 160 || strings.TrimSpace(in.Title) == "" ||
		strings.ContainsAny(in.Title, "\r\n\x00") || len(in.Notes) > 12000 || strings.ContainsAny(in.Notes, "\r\x00") {
		return errors.New("invalid or oversized release title or notes")
	}
	return nil
}

func validReleaseTag(tag string) bool { return len(tag) <= 64 && releaseTagPattern.MatchString(tag) }

func validReleaseCommit(commit string) bool {
	return releaseCommitPattern.MatchString(commit) && commit != strings.Repeat("0", 40)
}

func ReleaseContentHash(title, notes string) string {
	body, _ := json.Marshal([2]string{title, notes})
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func (c *Client) releaseRoute(owner, repo, tag string) (string, error) {
	if c.site != GitHub {
		return "", ErrUnsupported
	}
	if !validReleaseTag(tag) {
		return "", errors.New("expected a stable numeric release tag")
	}
	return repoPath(c.site, owner, repo)
}

type githubObject struct {
	Type string `json:"type"`
	SHA  string `json:"sha"`
}

func (c *Client) githubRef(ctx context.Context, route, ref string) (githubObject, error) {
	var r struct {
		Ref    string       `json:"ref"`
		Object githubObject `json:"object"`
	}
	if err := c.request(ctx, http.MethodGet, route+"/git/ref/"+ref, nil, &r); err != nil {
		return githubObject{}, err
	}
	if r.Ref != "refs/"+ref || !validReleaseCommit(r.Object.SHA) {
		return githubObject{}, errors.New("provider ref identity mismatch")
	}
	return r.Object, nil
}

func (c *Client) tagCommit(ctx context.Context, route, tag string) (string, error) {
	object, err := c.githubRef(ctx, route, "tags/"+tag)
	for hops := 0; err == nil && object.Type == "tag" && hops < 4; hops++ {
		var annotated struct {
			SHA    string       `json:"sha"`
			Object githubObject `json:"object"`
		}
		if err := c.request(ctx, http.MethodGet, route+"/git/tags/"+object.SHA, nil, &annotated); err != nil {
			return "", errors.New("provider could not verify the annotated tag object")
		}
		if annotated.SHA != object.SHA || !validReleaseCommit(annotated.Object.SHA) {
			return "", errors.New("provider annotated tag identity mismatch")
		}
		object = annotated.Object
	}
	if err != nil {
		return "", err
	}
	if object.Type != "commit" {
		return "", errors.New("tag does not resolve to a verified commit")
	}
	return object.SHA, nil
}

func (c *Client) Release(ctx context.Context, owner, repo, tag string) (ReleaseInfo, error) {
	route, err := c.releaseRoute(owner, repo, tag)
	if err != nil {
		return ReleaseInfo{}, err
	}
	info := ReleaseInfo{Tag: tag, State: "ABSENT"}
	info.Commit, err = c.tagCommit(ctx, route, tag)
	if err == nil {
		info.State = "TAG_ONLY"
	} else if !errors.Is(err, &HTTPError{Status: http.StatusNotFound}) {
		return ReleaseInfo{}, err
	}
	var remote struct {
		ID         int64  `json:"id"`
		Tag        string `json:"tag_name"`
		Title      string `json:"name"`
		Notes      string `json:"body"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
		Immutable  bool   `json:"immutable"`
	}
	err = c.request(ctx, http.MethodGet, route+"/releases/tags/"+tag, nil, &remote)
	if errors.Is(err, &HTTPError{Status: http.StatusNotFound}) {
		return info, nil
	}
	if err != nil {
		return ReleaseInfo{}, err
	}
	if remote.ID <= 0 || remote.Tag != tag {
		return ReleaseInfo{}, errors.New("provider release identity mismatch")
	}
	if remote.Draft || remote.Prerelease || info.Commit == "" {
		return ReleaseInfo{}, errors.New("tag exists without a verified stable published release")
	}
	info.Title = remote.Title
	info.State = "PUBLISHED"
	info.Immutable = remote.Immutable
	info.URL = "https://github.com/" + owner + "/" + repo + "/releases/tag/" + tag
	info.ContentHash = ReleaseContentHash(remote.Title, remote.Notes)
	return info, nil
}

func (c *Client) CheckRelease(ctx context.Context, owner, repo string, in ReleaseInput) (ReleaseInfo, error) {
	if err := in.Validate(); err != nil {
		return ReleaseInfo{}, err
	}
	route, err := c.releaseRoute(owner, repo, in.Tag)
	if err != nil {
		return ReleaseInfo{}, err
	}
	head, err := c.githubRef(ctx, route, "heads/main")
	if err != nil {
		return ReleaseInfo{}, err
	}
	if head.Type != "commit" || head.SHA != in.Commit {
		return ReleaseInfo{}, errors.New("remote main does not match the reviewed release commit")
	}
	info, err := c.Release(ctx, owner, repo, in.Tag)
	if err != nil {
		return ReleaseInfo{}, err
	}
	if info.Commit != "" && info.Commit != in.Commit {
		return ReleaseInfo{}, errors.New("existing tag points to another commit; will not move it")
	}
	if info.State == "PUBLISHED" && info.ContentHash != ReleaseContentHash(in.Title, in.Notes) {
		return ReleaseInfo{}, errors.New("release already exists with different title or notes; will not edit it")
	}
	return info, nil
}

func (c *Client) PublishRelease(ctx context.Context, owner, repo string, in ReleaseInput) (ReleaseInfo, error) {
	observed, err := c.CheckRelease(ctx, owner, repo, in)
	if err != nil {
		return ReleaseInfo{}, failure.Rejected("RELEASE_PREFLIGHT_REFUSED", "git_provider_change", "no release was written", err)
	}
	if observed.State == "PUBLISHED" {
		return observed, nil
	}
	route, err := c.releaseRoute(owner, repo, in.Tag)
	if err != nil {
		return ReleaseInfo{}, err
	}
	// A single request lets GitHub create the missing tag at the pinned SHA;
	// an already-existing tag is never moved, deleted or overwritten.
	payload := map[string]any{"tag_name": in.Tag, "target_commitish": in.Commit, "name": in.Title,
		"body": in.Notes, "draft": false, "prerelease": false}
	postErr := c.request(ctx, http.MethodPost, route+"/releases", payload, nil)
	after, readErr := c.Release(ctx, owner, repo, in.Tag)
	if readErr == nil && after.State == "PUBLISHED" && after.Commit == in.Commit &&
		after.ContentHash == ReleaseContentHash(in.Title, in.Notes) {
		return after, nil
	}
	var rejected *HTTPError
	if readErr == nil && after.State != "PUBLISHED" && errors.As(postErr, &rejected) &&
		(rejected.Status == http.StatusUnauthorized || rejected.Status == http.StatusForbidden || rejected.Status == http.StatusNotFound) {
		return ReleaseInfo{}, failure.Rejected("RELEASE_PROVIDER_REFUSED", "git_provider_change", "publication rejected; check GitHub Contents permission", postErr)
	}
	return ReleaseInfo{}, fmt.Errorf("%w: release and tag did not match the approved commit and contents", ErrUnknownEffect)
}
