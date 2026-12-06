package gitprovider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mcpshka/internal/distributedci"
)

// Artifact URLs are untrusted. Bearer credentials only reach the fixed API;
// signed object downloads get no Authorization header and no redirects.
func (p *CIProvider) sourceCraftArtifact(ctx context.Context, path string) ([]byte, error) {
	c := p.Client
	if strings.HasPrefix(path, "/") && !strings.HasPrefix(path, "//") {
		return c.ciRequest(ctx, "GET", path, nil)
	}
	u, e := url.Parse(path)
	if e != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return nil, distributedci.ErrEvidence
	}
	if u.Host == "api.sourcecraft.tech" {
		return c.ciRequest(ctx, "GET", u.RequestURI(), nil)
	}
	if u.Host != "storage.yandexcloud.net" && !strings.HasSuffix(u.Host, ".storage.yandexcloud.net") {
		return nil, distributedci.ErrEvidence
	}
	req, e := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if e != nil {
		return nil, distributedci.ErrEvidence
	}
	res, e := c.http.Do(req)
	if e != nil {
		return nil, errors.New("CI artifact unavailable")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, errors.New("CI artifact unavailable")
	}
	b, e := io.ReadAll(io.LimitReader(res.Body, 65537))
	if e != nil || len(b) > 65536 {
		return nil, distributedci.ErrEvidence
	}
	return b, nil
}

type scArtifact struct {
	Path   string `json:"local_path"`
	Status string `json:"status"`
	URL    string `json:"download_url"`
}

type scCube struct {
	Slug      string       `json:"slug"`
	Artifacts []scArtifact `json:"artifacts"`
}

type scRun struct {
	Slug   string `json:"slug"`
	Status string `json:"status"`
	Dates  struct {
		Created time.Time `json:"created_at"`
	} `json:"dates"`
	Workflows []struct {
		Slug  string `json:"slug"`
		Tasks []struct {
			Slug  string   `json:"slug"`
			Cubes []scCube `json:"cubes"`
		} `json:"tasks"`
	} `json:"workflows"`
}

// sourceCraftRuns returns the recent runs with every cube's artifacts. The run
// list carries no tasks (29.11: tasks=[]), and a run's own view gives empty
// download URLs, so each run is read whole and each cube's artifacts are
// fetched from cicd/artifacts, where the signed URL lives.
// sourceCraftSince is the first dispatch of this commit to SourceCraft minus
// a margin: older runs cannot hold its shards, and reading each of the 20
// recent runs whole made a publish take ~75 s (30.11). Zero reads them all.
func (p *CIProvider) sourceCraftSince(commit string) time.Time {
	var first time.Time
	entries, _ := os.ReadDir(p.journalDir(commit))
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "sourcecraft-") || strings.HasSuffix(e.Name(), ".stuck") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(p.journalDir(commit), e.Name()))
		stamp, perr := time.Parse(time.RFC3339Nano, strings.SplitN(string(b), "\n", 2)[0])
		if err == nil && perr == nil && (first.IsZero() || stamp.Before(first)) {
			first = stamp
		}
	}
	if first.IsZero() {
		return first
	}
	return first.Add(-2 * time.Minute)
}

func (p *CIProvider) sourceCraftRuns(ctx context.Context, since time.Time) ([]scRun, error) {
	var list struct {
		Runs []scRun `json:"runs"`
	}
	if e := p.Client.ciJSON(ctx, "GET", p.route()+"/cicd/runs?page_size=20", nil, &list); e != nil {
		return nil, e
	}
	out := make([]scRun, 0, len(list.Runs))
	for _, r := range list.Runs {
		if !since.IsZero() && !r.Dates.Created.IsZero() && r.Dates.Created.Before(since) {
			continue
		}
		if r.Slug != "" && !hasCubes(r) {
			var full scRun
			if e := p.Client.ciJSON(ctx, "GET", p.route()+"/cicd/runs/"+url.PathEscape(r.Slug), nil, &full); e != nil {
				return nil, e
			}
			r = full
		}
		for wi, w := range r.Workflows {
			for ti, t := range w.Tasks {
				for ci, c := range t.Cubes {
					if !needsURL(c.Artifacts) || r.Slug == "" {
						continue
					}
					var a struct {
						Artifacts []scArtifact `json:"artifacts"`
					}
					path := p.route() + "/cicd/artifacts/" + url.PathEscape(r.Slug) + "/" + url.PathEscape(w.Slug) + "/" + url.PathEscape(t.Slug) + "/" + url.PathEscape(c.Slug)
					if e := p.Client.ciJSON(ctx, "GET", path, nil, &a); e != nil {
						return nil, e
					}
					r.Workflows[wi].Tasks[ti].Cubes[ci].Artifacts = a.Artifacts
				}
			}
		}
		out = append(out, r)
	}
	return out, nil
}

func hasCubes(r scRun) bool {
	for _, w := range r.Workflows {
		for _, t := range w.Tasks {
			if len(t.Cubes) != 0 {
				return true
			}
		}
	}
	return false
}

func needsURL(as []scArtifact) bool {
	for _, a := range as {
		if a.Status == "success" && a.URL == "" {
			return true
		}
	}
	return false
}

func (p *CIProvider) loadSourceCraft(ctx context.Context, plan distributedci.Plan) error {
	runs, e := p.sourceCraftRuns(ctx, p.sourceCraftSince(plan.Commit))
	if e != nil {
		return e
	}
	for _, r := range runs {
		for _, w := range r.Workflows {
			for _, t := range w.Tasks {
				for _, c := range t.Cubes {
					for _, a := range c.Artifacts {
						if a.Status != "success" || (a.Path != "report.json" && !strings.HasSuffix(a.Path, "/report.json")) {
							continue
						}
						raw, e := p.sourceCraftArtifact(ctx, a.URL)
						if e != nil {
							return e
						}
						var o distributedci.Observation
						if json.Unmarshal(raw, &o) != nil {
							return distributedci.ErrEvidence
						}
						// Other snapshots and the independent complement workflow are unrelated.
						if o.Commit != plan.Commit || o.Provider != "sourcecraft" {
							continue
						}
						o.RunSlug = r.Slug
						if plan.Check(o) != nil || o.State == "PASS" && r.Status != "success" {
							return distributedci.ErrEvidence
						}
						prev, ok := p.cache[o.Shard]
						if !ok || o.State == "CODE_FAIL" || prev.State != "CODE_FAIL" && prev.State != "PASS" {
							if o.State == "CODE_FAIL" {
								o.Failure = p.sourceCraftFailure(ctx, r.Slug, w.Slug, t.Slug, c.Slug)
							}
							p.cache[o.Shard] = o
						}
					}
				}
			}
		}
	}
	return nil
}

func (p *CIProvider) fetchSourceCraftBuild(ctx context.Context, plan distributedci.Plan, o distributedci.Observation, a distributedci.Artifact) ([]byte, error) {
	runs, e := p.sourceCraftRuns(ctx, p.sourceCraftSince(plan.Commit))
	if e != nil {
		return nil, e
	}
	for _, r := range runs {
		if r.Status != "success" {
			continue
		}
		for _, w := range r.Workflows {
			for _, t := range w.Tasks {
				for _, c := range t.Cubes {
					matched := false
					for _, art := range c.Artifacts {
						if art.Status == "success" && (art.Path == "report.json" || strings.HasSuffix(art.Path, "/report.json")) {
							raw, e := p.sourceCraftArtifact(ctx, art.URL)
							var report distributedci.Observation
							if e == nil && json.Unmarshal(raw, &report) == nil && plan.Check(report) == nil && report.Shard == o.Shard && report.State == "PASS" {
								matched = true
							}
						}
					}
					if !matched {
						continue
					}
					for _, art := range c.Artifacts {
						if art.Status == "success" && (art.Path == a.Path || strings.TrimSuffix(art.Path, "/") == "out/distributed") {
							// Reuse the same credential boundary, with the binary output budget.
							raw, e := p.sourceCraftDownloadBuild(ctx, art.URL)
							if e != nil || art.Path == a.Path {
								return raw, e
							}
							return unpackCIArtifact(raw, a)
						}
					}
				}
			}
		}
	}
	return nil, errors.New("SourceCraft build artifact unavailable")
}
func (p *CIProvider) sourceCraftDownloadBuild(ctx context.Context, path string) ([]byte, error) {
	u, e := url.Parse(path)
	if e != nil {
		return nil, distributedci.ErrEvidence
	}
	if strings.HasPrefix(path, "/") && !strings.HasPrefix(path, "//") {
		return p.Client.downloadCI(ctx, path)
	}
	if u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return nil, distributedci.ErrEvidence
	}
	if u.Host == "api.sourcecraft.tech" {
		return p.Client.downloadCI(ctx, u.RequestURI())
	}
	if u.Host != "storage.yandexcloud.net" && !strings.HasSuffix(u.Host, ".storage.yandexcloud.net") {
		return nil, distributedci.ErrEvidence
	}
	req, e := http.NewRequestWithContext(ctx, "GET", path, nil)
	if e != nil {
		return nil, e
	}
	res, e := p.Client.http.Do(req)
	if e != nil {
		return nil, errors.New("CI artifact download unavailable")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, errors.New("CI artifact unavailable")
	}
	raw, e := io.ReadAll(io.LimitReader(res.Body, (64<<20)+1))
	if e != nil || len(raw) > 64<<20 {
		return nil, distributedci.ErrEvidence
	}
	return raw, nil
}
