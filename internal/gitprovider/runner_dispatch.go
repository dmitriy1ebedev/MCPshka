package gitprovider

import (
	"context"
	"errors"
	"net/url"
	"regexp"
)

// RunnerCIProvider selects the same public route as the audited shard export.
func RunnerCIProvider(c *Client, private bool) CIProvider {
	return CIProvider{Client: c, public: !private}
}

func (p *CIProvider) ProbeRunner(ctx context.Context) error {
	if !p.public {
		if err := p.Client.RequirePrivateCI(ctx, p.route()); err != nil {
			return err
		}
	}
	return p.Probe(ctx)
}

// DispatchOpenCore starts the workflow already installed by the open-core
// export. Public jobs carry no pull-runner registration or private archives.
func (p *CIProvider) DispatchOpenCore(ctx context.Context) error {
	if _, ok := publicCI[p.Client.site]; !p.public || !ok {
		return ErrUnsupported
	}
	route := p.route()
	path := route + "/actions/workflows/open-core.yml/dispatches"
	payload := map[string]any{"ref": "main"}
	switch p.Client.site {
	case GitVerse:
		path += "?branch=main"
		payload = map[string]any{}
	case MosHub:
		path = route + "/pipeline"
	case SourceCraft:
		path = route + "/cicd/runs"
		payload = map[string]any{"head": map[string]string{"branch": "main"}, "workflows": []map[string]string{{"name": "test"}}}
	}
	return p.Client.ciJSON(ctx, "POST", path, payload, nil)
}

var runnerToken = regexp.MustCompile(`^mrt_[a-f0-9]{64}$`)

// DispatchRunner asks the site's CI to start one temporary pull runner with
// MCPshka's origin and a one-time registration token (S5.GO: replaces
// packaging/*/runner_wake.py). One POST, never replayed: any error may
// follow acceptance, so the caller reports DO_NOT_REPLAY.
func (c *Client) DispatchRunner(ctx context.Context, origin, token string) error {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || !runnerToken.MatchString(token) {
		return errors.New("invalid_runner_credentials")
	}
	inputs := map[string]string{"url": origin, "token": token}
	switch c.site {
	case GitHub:
		_, err = c.ciRequest(ctx, "POST", c.ciRoute()+"/actions/workflows/runner.yml/dispatches", map[string]any{"ref": "main", "inputs": inputs})
	case GitVerse:
		_, err = c.ciRequest(ctx, "POST", c.ciRoute()+"/actions/workflows/runner.yml/dispatches?branch=main", inputs)
	case MosHub:
		_, err = c.ciRequest(ctx, "POST", c.ciRoute()+"/pipeline", map[string]any{"ref": "main", "variables": []map[string]string{
			{"key": "MCPSHKA_RUNNER_URL", "value": origin}, {"key": "MCPSHKA_RUNNER_TOKEN", "value": token}}})
	default:
		return ErrUnsupported
	}
	return err
}
