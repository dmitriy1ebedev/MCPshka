package artifacts

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// PublishSelection describes commit-pinned exports or manifest-approved import
// IDs. The caller never supplies a filesystem path for an import or a route.
type PublishSelection struct {
	Repository   string   `json:"path,omitempty"`
	Commit       string   `json:"commit,omitempty"`
	Artifacts    []string `json:"artifacts,omitempty"`
	ImportIDs    []string `json:"import_ids,omitempty"`
	ZIPName      string   `json:"zip_name,omitempty"`
	TTLSeconds   int64    `json:"ttl_seconds,omitempty"`
	AdminSession string   `json:"admin_session_id"`
	LeaseToken   string   `json:"lease_token,omitempty"`
	Key          string   `json:"idempotency_key"`
}
type PublicationGrant struct {
	Principal       string
	TailnetAudience string
	Files           []PublicationInput
}

// AuthorizePublication checks owner Face ID and either the protected import
// manifest or the project's writer lease and immutable exports. It stages
// synchronously, with the project guard held when applicable, using trusted
// server-side identities.
type AuthorizePublication func(ctx context.Context, in PublishSelection, stage func(PublicationGrant) error) error
type OwnerDelivery struct {
	store     *PublicationStore
	verifier  *PublicationVerifier
	authorize AuthorizePublication
	probeSlot chan struct{}
}
type OwnerDeliveryResult struct {
	OperationID string                    `json:"operation_id"`
	Status      string                    `json:"status"`
	HTTPCheck   string                    `json:"http_check"`
	ExpiresAt   time.Time                 `json:"expires_at"`
	Downloads   []VerifiedPublicationFile `json:"downloads,omitempty"`
}

var publicationCommit = regexp.MustCompile("^[0-9a-f]{40}$")

func NewOwnerDelivery(s *PublicationStore, v *PublicationVerifier, a AuthorizePublication) (*OwnerDelivery, error) {
	if s == nil || v == nil || a == nil {
		return nil, errors.New("artifact delivery requires storage, a verified origin and an authorization adapter")
	}
	return &OwnerDelivery{store: s, verifier: v, authorize: a, probeSlot: make(chan struct{}, 1)}, nil
}
func (d *OwnerDelivery) Publish(ctx context.Context, in PublishSelection) (OwnerDeliveryResult, error) {
	if !validPublicationIdentity(in.AdminSession) || !validPublicationIdentity(in.Key) {
		return OwnerDeliveryResult{}, errors.New("publication requires Face ID and a retry key")
	}
	importing := len(in.ImportIDs) > 0
	if importing {
		if len(in.ImportIDs) > maxPublicationFiles || in.Repository != "" || in.Commit != "" || len(in.Artifacts) != 0 || in.LeaseToken != "" {
			return OwnerDeliveryResult{}, errors.New("approved import cannot be mixed with a project publication")
		}
		seen := map[string]bool{}
		for _, id := range in.ImportIDs {
			if !publicationDigest.MatchString(id) || seen[id] {
				return OwnerDeliveryResult{}, errors.New("invalid or duplicate approved import ID")
			}
			seen[id] = true
		}
	} else if !filepath.IsAbs(in.Repository) || filepath.Clean(in.Repository) != in.Repository || in.Repository == "/" || !publicationCommit.MatchString(in.Commit) || !validPublicationIdentity(in.LeaseToken) || len(in.Artifacts) < 1 || len(in.Artifacts) > maxPublicationFiles {
		return OwnerDeliveryResult{}, errors.New("not a commit-pinned project publication request")
	}
	if in.TTLSeconds == 0 {
		in.TTLSeconds = 600
	}
	if in.TTLSeconds < 60 || in.TTLSeconds > int64(maxPublicationTTL/time.Second) {
		return OwnerDeliveryResult{}, errors.New("invalid publication TTL")
	}
	seen := map[string]bool{}
	for _, rel := range in.Artifacts {
		if !filepath.IsLocal(rel) || filepath.Clean(rel) != rel || strings.ContainsAny(rel, "\\:") || rel == "." || len(rel) > 512 || seen[rel] {
			return OwnerDeliveryResult{}, errors.New("invalid or duplicate project artifact reference")
		}
		seen[rel] = true
	}
	refs, _ := json.Marshal(struct {
		Repository, Commit string
		Artifacts          []string
	}{in.Repository, in.Commit, in.Artifacts})
	count := len(in.Artifacts)
	if importing {
		refs, _ = json.Marshal(struct{ ApprovedImports []string }{in.ImportIDs})
		count = len(in.ImportIDs)
	}
	var p Publication
	var principal string
	called := false
	err := d.authorize(ctx, in, func(g PublicationGrant) error {
		if called || len(g.Files) != count {
			return errors.New("publication grant does not match the batch")
		}
		called = true
		principal = g.Principal
		var err error
		p, err = d.store.Publish(ctx, PublicationRequest{Principal: g.Principal, Audience: g.TailnetAudience, Key: in.Key, TTL: time.Duration(in.TTLSeconds) * time.Second, Files: g.Files, ZIPName: in.ZIPName, ScopePin: pubHash(refs)})
		return err
	})
	if err != nil {
		return OwnerDeliveryResult{}, err
	}
	if !called || p.ID == "" {
		return OwnerDeliveryResult{}, errors.New("publication authorization did not produce a staged receipt")
	}
	return d.probe(ctx, principal, p, true), nil
}

// Status reports the durable receipt and optionally repeats the read-only
// HTTPS verification. The retry key is scoped to the authenticated owner.
func (d *OwnerDelivery) Status(ctx context.Context, principal, id, key string, verify bool) (OwnerDeliveryResult, error) {
	if !validPublicationIdentity(principal) || (id == "") == (key == "") {
		return OwnerDeliveryResult{}, errors.New("exactly one publication ID or retry key is required")
	}
	if key != "" {
		if !validPublicationIdentity(key) {
			return OwnerDeliveryResult{}, errors.New("invalid publication retry key")
		}
		identity, _ := json.Marshal([2]string{principal, key})
		id = pubHash(identity)
	}
	if !publicationDigest.MatchString(id) {
		return OwnerDeliveryResult{}, errors.New("invalid publication ID")
	}
	p, err := d.store.Status(principal, id)
	if errors.Is(err, ErrPublicationNotFound) {
		return OwnerDeliveryResult{OperationID: id, Status: "NOT_FOUND", HTTPCheck: "NOT_RUN"}, nil
	}
	if err != nil {
		return OwnerDeliveryResult{}, err
	}
	return d.probe(ctx, principal, p, verify), nil
}

func (d *OwnerDelivery) probe(ctx context.Context, principal string, p Publication, verify bool) OwnerDeliveryResult {
	out := OwnerDeliveryResult{OperationID: p.ID, Status: p.Status, HTTPCheck: "NOT_RUN", ExpiresAt: p.ExpiresAt}
	if p.Status != "STAGED" || !verify {
		return out
	}
	// Stage/lease has ended before probing the private HTTPS route. Permit only
	// one probe bundle at a time; a saturated verifier retains the same receipt.
	select {
	case d.probeSlot <- struct{}{}:
		defer func() { <-d.probeSlot }()
	default:
		out.HTTPCheck = "BUSY"
		return out
	}
	links, err := d.verifier.Verify(ctx, p)
	// HEAD/Range/GET can outlive a grant. Read the owner-bound receipt again
	// before returning links; a completed transfer does not renew the grant.
	current, readErr := d.store.Status(principal, p.ID)
	if errors.Is(readErr, ErrPublicationNotFound) {
		out.Status = "NOT_FOUND"
		return out
	}
	if readErr != nil || !current.ExpiresAt.Equal(p.ExpiresAt) || !slices.Equal(current.Files, p.Files) {
		out.Status = "UNKNOWN"
		return out
	}
	if current.Status != "STAGED" {
		out.Status = current.Status
		return out
	}
	if err != nil {
		out.HTTPCheck = "FAILED"
		return out
	}
	out.Status = "PUBLISHED"
	out.HTTPCheck = "PASS"
	out.Downloads = links
	return out
}
