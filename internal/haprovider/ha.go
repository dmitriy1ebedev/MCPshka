// Package haprovider is a bounded Home Assistant REST client for MCPshka.
// The long-lived token lives in MCPshka state, never in tool arguments or
// replies; every response is size-capped and marked untrusted.
package haprovider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"mcpshka/internal/failure"
	"mcpshka/internal/site"
)

const (
	DefaultURL       = "http://127.0.0.1:8123"
	DefaultTokenPath = "/var/lib/mcpshka/secrets/ha.token"
	maxBody          = 4 << 20
	maxStates        = 500
)

var (
	entityPattern  = regexp.MustCompile(`^[a-z_][a-z0-9_]*\.[a-z0-9_]+$`)
	servicePattern = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)
)

type Client struct {
	URL       string
	TokenPath string
	HTTP      *http.Client
}

func New() *Client {
	url := strings.TrimRight(os.Getenv("MCPSHKA_HA_URL"), "/")
	if url == "" {
		url = DefaultURL
	}
	path := os.Getenv("MCPSHKA_HA_TOKEN_FILE")
	if path == "" {
		path = DefaultTokenPath
	}
	return &Client{URL: url, TokenPath: path, HTTP: &http.Client{Timeout: 20 * time.Second}}
}

type State struct {
	EntityID     string         `json:"entity_id"`
	State        string         `json:"state"`
	FriendlyName string         `json:"friendly_name,omitempty"`
	LastChanged  string         `json:"last_changed,omitempty"`
	Attributes   map[string]any `json:"attributes,omitempty"`
}

type StatesResult struct {
	Trust     string  `json:"trust"`
	Total     int     `json:"total"`
	States    []State `json:"states"`
	Truncated bool    `json:"truncated"`
}

func (c *Client) token() (string, error) {
	// R10: the systemd credential mcpshka.ha-token, when imported, wins.
	if raw, err := site.Credential("ha-token", ""); err == nil && strings.TrimSpace(string(raw)) != "" {
		return strings.TrimSpace(string(raw)), nil
	}
	info, err := os.Stat(c.TokenPath)
	if err != nil {
		return "", fmt.Errorf("Home Assistant token unavailable at %s: %w", c.TokenPath, err)
	}
	if info.Mode().Perm()&0077 != 0 {
		return "", errors.New("Home Assistant token file must be private (0600)")
	}
	raw, err := os.ReadFile(c.TokenPath)
	if err != nil {
		return "", err
	}
	t := strings.TrimSpace(string(raw))
	if t == "" || len(t) > 4096 {
		return "", errors.New("Home Assistant token file is empty or oversized")
	}
	return t, nil
}

func (c *Client) do(ctx context.Context, method, path string, body any, out any) error {
	token, err := c.token()
	if err != nil {
		return err
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.URL+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("Home Assistant unreachable: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return err
	}
	if len(raw) > maxBody {
		return errors.New("Home Assistant response exceeds 4 MiB")
	}
	if resp.StatusCode/100 != 2 {
		msg := strings.TrimSpace(string(raw))
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return &statusError{fmt.Sprintf("Home Assistant %s %s: HTTP %d %s", method, path, resp.StatusCode, msg), resp.StatusCode}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(raw, out)
}

func compact(s State, full bool) State {
	if name, ok := s.Attributes["friendly_name"].(string); ok {
		s.FriendlyName = name
	}
	if !full {
		s.Attributes = nil
	}
	return s
}

// States lists entities, optionally by domain prefix and a case-insensitive
// substring of entity id or friendly name, without attributes.
func (c *Client) States(ctx context.Context, domain, query string, limit int) (StatesResult, error) {
	if domain != "" && !servicePattern.MatchString(domain) {
		return StatesResult{}, errors.New("invalid domain")
	}
	if limit <= 0 || limit > maxStates {
		limit = 100
	}
	var all []State
	if err := c.do(ctx, http.MethodGet, "/api/states", nil, &all); err != nil {
		return StatesResult{}, err
	}
	q := strings.ToLower(strings.TrimSpace(query))
	out := StatesResult{Trust: "UNTRUSTED", States: []State{}}
	sort.Slice(all, func(i, j int) bool { return all[i].EntityID < all[j].EntityID })
	for _, s := range all {
		s = compact(s, false)
		if domain != "" && !strings.HasPrefix(s.EntityID, domain+".") {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(s.EntityID+" "+s.FriendlyName), q) {
			continue
		}
		out.Total++
		if len(out.States) < limit {
			out.States = append(out.States, s)
		} else {
			out.Truncated = true
		}
	}
	return out, nil
}

// State returns one entity with attributes.
func (c *Client) State(ctx context.Context, entity string) (State, error) {
	if !entityPattern.MatchString(entity) {
		return State{}, errors.New("invalid entity_id")
	}
	var s State
	if err := c.do(ctx, http.MethodGet, "/api/states/"+entity, nil, &s); err != nil {
		return State{}, err
	}
	return compact(s, true), nil
}

type CheckResult struct {
	Result string `json:"result"`
	Errors string `json:"errors,omitempty"`
}

// CheckConfig validates configuration.yaml without applying it.
func (c *Client) CheckConfig(ctx context.Context) (CheckResult, error) {
	var out struct {
		Result string  `json:"result"`
		Errors *string `json:"errors"`
	}
	if err := c.do(ctx, http.MethodPost, "/api/config/core/check_config", nil, &out); err != nil {
		return CheckResult{}, err
	}
	r := CheckResult{Result: out.Result}
	if out.Errors != nil {
		r.Errors = *out.Errors
	}
	return r, nil
}

// statusError is a non-2xx answer: Home Assistant received the request.
type statusError struct {
	text string
	code int
}

func (e *statusError) Error() string { return e.text }

type CallResult struct {
	ServiceResponse map[string]any `json:"service_response,omitempty"`
	BackupID        string         `json:"backup_id,omitempty"`
	SizeBytes       int64          `json:"size_bytes,omitempty"`
	Domain          string         `json:"domain"`
	Service         string         `json:"service"`
	Changed         []State        `json:"changed"`
}

// CallService invokes one service; reload_* and homeassistant.* reloads are
// ordinary services. Attributes of changed entities are omitted.
func (c *Client) CallService(ctx context.Context, domain, service string, data map[string]any) (CallResult, error) {
	if !servicePattern.MatchString(domain) || !servicePattern.MatchString(service) {
		return CallResult{}, errors.New("invalid domain or service")
	}
	if domain == "homeassistant" && (service == "stop" || service == "restart") {
		return CallResult{}, errors.New("stopping or restarting Home Assistant is an owner action; use docker_action restart homeassistant")
	}
	if data == nil {
		data = map[string]any{}
	}
	var changed []State
	if err := c.do(ctx, http.MethodPost, "/api/services/"+domain+"/"+service, data, &changed); err != nil {
		// HA answered 4xx: it refused the request, nothing ran. Only a lost
		// transport or a 5xx leaves the effect unknown.
		var status *statusError
		if errors.As(err, &status) && status.code < 500 {
			return CallResult{}, failure.Rejected("HA_SERVICE_REFUSED", "ha_service_call", "Home Assistant refused the service request", err)
		}
		return CallResult{}, failure.NewHold(failure.FencedUnknown, "HA_EFFECT_UNVERIFIED", "ha_service_call", "Home Assistant has not verified the effect of the service request", err)
	}
	out := CallResult{Domain: domain, Service: service, Changed: []State{}}
	for i, s := range changed {
		if i >= 50 {
			break
		}
		out.Changed = append(out.Changed, compact(s, false))
	}
	return out, nil
}

// CallServiceWithResponse keeps the default service call unchanged unless response data was requested.
func (c *Client) CallServiceWithResponse(ctx context.Context, domain, service string, data map[string]any, respond bool) (CallResult, error) {
	if respond {
		return c.CallServiceResponse(ctx, domain, service, data)
	}
	return c.CallService(ctx, domain, service, data)
}

// CallServiceResponse requests an explicitly allowed read-only diagnostic.
// SupportsResponse is an HA response contract, not authority to disclose data.
func (c *Client) CallServiceResponse(ctx context.Context, domain, service string, data map[string]any) (CallResult, error) {
	if domain != "venta_homekit_native" || service != "log_diagnostics" || len(data) != 0 {
		return CallResult{}, failure.Rejected("HA_RESPONSE_NOT_ALLOWED", "ha_service_call", "service response is allowed only for Venta diagnostics without service data", nil)
	}
	var reply struct {
		Changed  []json.RawMessage `json:"changed_states"`
		Response json.RawMessage   `json:"service_response"`
	}
	if err := c.do(ctx, http.MethodPost, "/api/services/"+domain+"/"+service+"?return_response", map[string]any{}, &reply); err != nil {
		var status *statusError
		if errors.As(err, &status) && status.code < 500 {
			return CallResult{}, failure.Rejected("HA_SERVICE_REFUSED", "ha_service_call", fmt.Sprintf("Home Assistant declined the diagnostic request (HTTP %d)", status.code), nil)
		}
		return CallResult{}, failure.NewHold(failure.FencedUnknown, "HA_EFFECT_UNVERIFIED", "ha_service_call", "Home Assistant did not provide a verified diagnostic response", nil)
	}
	// The diagnostics contract never changes entities. Do not copy upstream
	// changed-state records or unreviewed content into the reply or receipt.
	if len(reply.Changed) != 0 || len(reply.Response) == 0 || len(reply.Response) > 16<<10 {
		return CallResult{}, failure.NewHold(failure.FencedUnknown, "HA_DIAGNOSTIC_RESPONSE_INVALID", "ha_service_call", "invalid or oversized diagnostic response", nil)
	}
	response, err := sanitizeVentaDiagnostic(reply.Response)
	if err != nil {
		return CallResult{}, failure.NewHold(failure.FencedUnknown, "HA_DIAGNOSTIC_RESPONSE_INVALID", "ha_service_call", "invalid diagnostic response schema", nil)
	}
	return CallResult{Domain: domain, Service: service, Changed: []State{}, ServiceResponse: response}, nil
}

var diagnosticVersion = regexp.MustCompile(`^[0-9]{1,4}\.[0-9]{1,3}\.[0-9]{1,3}(?:(?:b|rc|dev)[0-9]{1,3})?$`)

func sanitizeVentaDiagnostic(raw json.RawMessage) (map[string]any, error) {
	var values map[string]json.RawMessage
	if err := json.Unmarshal(raw, &values); err != nil || string(values["schema"]) != "1" {
		return nil, errors.New("unknown Venta diagnostics schema")
	}
	categories := map[string][]string{
		"configuration":         {"complete", "incomplete"},
		"localtuya":             {"loaded", "not_loaded", "not_configured", "unknown"},
		"humidifier":            {"on", "off", "missing", "unknown", "unavailable"},
		"source_mode":           {"auto", "manual", "sleep", "missing", "unknown", "unrecognized", "off", "unavailable"},
		"homekit_bridge":        {"ready", "not_ready", "missing", "unknown", "unavailable"},
		"homekit_layout_change": {"unchanged", "aid_order_only", "layout_changed", "unverified"},
		"recommendation":        {"review_venta_configuration", "check_localtuya_configuration", "check_localtuya_load_state", "check_localtuya_connection_logs", "check_existing_homekit_bridge", "check_missing_linked_entities", "check_localtuya_mode_mapping", "none"},
		"protocol_error":        {"not_available_from_entity_state"},
	}
	out := map[string]any{"schema": 1}
	for _, key := range []string{"integration_version", "home_assistant_version", "localtuya_version"} {
		var value string
		if json.Unmarshal(values[key], &value) == nil && (value == "unknown" || diagnosticVersion.MatchString(value)) {
			out[key] = value
		}
	}
	for key, allowed := range categories {
		var value string
		if json.Unmarshal(values[key], &value) != nil {
			continue
		}
		for _, candidate := range allowed {
			if candidate == value {
				out[key] = value
				break
			}
		}
	}
	return out, nil
}
