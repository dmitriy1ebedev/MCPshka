// Package passkeycred is the WebAuthn relying party of root approvals: the
// fixed HTTPS origin and the enrolled owner credentials. Policy (what an
// approval allows) stays in the broker.
package passkeycred

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/go-webauthn/webauthn/webauthn"

	"mcpshka/internal/releaseapplystatus"
)

// User is the single owner and up to four enrolled credentials.
type User struct {
	ID          []byte                `json:"id"`
	Credentials []webauthn.Credential `json:"credentials"`
}

func (u User) WebAuthnID() []byte                         { return u.ID }
func (u User) WebAuthnName() string                       { return "MCPshka owner" }
func (u User) WebAuthnDisplayName() string                { return "MCPshka root approvals" }
func (u User) WebAuthnCredentials() []webauthn.Credential { return u.Credentials }

// Config reads the fixed HTTPS origin from originFile (root-protected).
func Config(originFile string) (*webauthn.WebAuthn, string, error) {
	raw, _, err := releaseapplystatus.ReadProtected(originFile)
	if err != nil {
		return nil, "", errors.New("passkey HTTPS origin not provisioned")
	}
	origin := strings.TrimSpace(string(raw))
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return nil, "", errors.New("passkey origin must be a fixed HTTPS origin")
	}
	rp, err := webauthn.New(&webauthn.Config{RPID: u.Hostname(), RPDisplayName: "MCPshka", RPOrigins: []string{origin}})
	if err != nil {
		return nil, "", fmt.Errorf("passkey relying party configuration invalid: %w", err)
	}
	return rp, origin, nil
}

// ReadUser loads the enrolled credentials from storeFile.
func ReadUser(storeFile string) (User, error) {
	raw, _, err := releaseapplystatus.ReadProtected(storeFile)
	if err != nil {
		return User{}, errors.New("passkey not enrolled")
	}
	var u User
	if err = json.Unmarshal(raw, &u); err != nil || len(u.ID) < 16 || len(u.Credentials) < 1 || len(u.Credentials) > 4 {
		return User{}, errors.New("invalid passkey credential store")
	}
	return u, nil
}
