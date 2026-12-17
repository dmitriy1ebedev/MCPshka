package gitprovider

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
)

// CloneResult is the checkout a provider clone produced.
type CloneResult struct {
	Provider Site   `json:"provider"`
	Repo     string `json:"repo"`
	Head     string `json:"head"`
	State    string `json:"state"`
}

// authHeader is the provider's Git HTTP credential header for token.
func authHeader(site Site, token string) string {
	if site == GitVerse {
		return "Authorization: Bearer " + token
	}
	username := "x-access-token"
	if site == MosHub {
		username = "oauth2"
	}
	return "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(username+":"+token))
}

// Clone fills an empty adopted project directory from the exact provider
// repository (MCP-305: a project that lived only on GitVerse sent the chat
// to RDC). Only an empty directory is accepted, so nothing is overwritten.
func (c *Client) Clone(ctx context.Context, dir, owner, name string) (CloneResult, error) {
	u, err := remoteURL(c.site, owner, name)
	if err != nil {
		return CloneResult{}, err
	}
	result := CloneResult{Provider: c.site, Repo: owner + "/" + name, State: "UNVERIFIED"}
	if err := checkWorkdir(dir); err != nil {
		return result, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return result, errors.New("project directory unreadable")
	}
	if len(entries) != 0 {
		return result, errors.New("project directory is not empty; clone only into the empty directory project_repo_adopt created")
	}
	token, err := c.token(c.site)
	if err != nil {
		return result, err
	}
	if _, err := runGitWithAuth(ctx, dir, "http."+u+".extraHeader", authHeader(c.site, token),
		"-c", "http.followRedirects=false", "clone", "--no-hardlinks", "--origin", string(c.site), "--", u, "."); err != nil {
		return result, errors.New("provider clone failed: auth, TLS, size over the 2 min budget or missing repository")
	}
	head, err := runGit(ctx, dir, "", "rev-parse", "HEAD")
	if err != nil || !shaRE.MatchString(head) {
		return result, errors.New("cloned HEAD unavailable")
	}
	result.Head, result.State = head, "CLONED"
	return result, nil
}
