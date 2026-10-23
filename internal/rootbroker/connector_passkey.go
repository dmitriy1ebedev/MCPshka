package rootbroker

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
)

// A remote MCP connector (claude.ai) gets an OAuth token only after the
// owner's Face ID: the controller binds the pending authorization (client,
// redirect, PKCE challenge, state) into one digest, root asks for a passkey
// assertion on exactly that digest, and the controller may consume the
// approval once, within minutes. Root never sees or issues the token.

const (
	connectorScope    = "mcp_connector"
	connectorOwner    = "mcp-connector"
	connectorGrantTTL = 10 * time.Minute
)

type connectorGrant struct {
	ID           string    `json:"id"`
	Binding      string    `json:"binding"`
	AuthorizedAt time.Time `json:"authorized_at"`
	Consumed     bool      `json:"consumed"`
}

func connectorGrantPath(id string) string { return filepath.Join(taskRoot, "connector-"+id+".json") }

func connectorBegin(id, binding string) (passkeyPublic, error) {
	rp, origin, e := passkeyConfig()
	if e != nil {
		return passkeyPublic{}, e
	}
	if !validHex(id, 32) || !validHash(binding) {
		return passkeyPublic{}, errors.New("invalid connector authorization")
	}
	u, e := readPasskeyUser()
	if e != nil {
		return passkeyPublic{}, e
	}
	options, session, e := rp.BeginLogin(u, webauthn.WithUserVerification(protocol.VerificationRequired), webauthn.WithLoginOrigin(origin))
	if e != nil {
		return passkeyPublic{}, e
	}
	raw, e := json.Marshal(options)
	if e != nil {
		return passkeyPublic{}, e
	}
	p := passkeySession{PlanVersion: rootTaskPlanVersion, ID: id, Owner: connectorOwner, Scope: connectorScope, LiveSHA: binding, ExpiresAt: time.Now().Add(passkeySessionTTL), Data: *session, Options: raw, Purpose: "Подключить Claude (claude.ai) к MCPshka"}
	if e = writeRootOnly(passkeySessionPath(id), p, true); e != nil {
		return passkeyPublic{}, errors.New("connector authorization already exists")
	}
	return connectorPublic(p, origin), nil
}

func connectorPublic(p passkeySession, origin string) passkeyPublic {
	return passkeyPublic{PlanVersion: p.PlanVersion, TaskID: p.ID, State: "pending", Origin: origin, Options: p.Options, ExpiresAt: p.ExpiresAt, Scope: p.Scope, Purpose: p.Purpose}
}

func connectorFinish(id, blob string) (passkeyPublic, error) {
	if !validHex(id, 32) || len(blob) == 0 || len(blob) > 12000 {
		return passkeyPublic{}, errors.New("invalid connector assertion")
	}
	// Serialize the shared passkey counter with the other approvals.
	lock, e := openMutationLock(filepath.Join(taskRoot, "ha-automations.lock"))
	if e != nil {
		return passkeyPublic{}, e
	}
	defer lock.Close()
	p, e := readPasskeySession(passkeySessionPath(id))
	if e != nil {
		return passkeyPublic{}, e
	}
	if p.ID != id || p.Scope != connectorScope || p.Owner != connectorOwner || !validHash(p.LiveSHA) {
		return passkeyPublic{}, errors.New("invalid connector binding")
	}
	rp, origin, e := passkeyConfig()
	if e != nil {
		return passkeyPublic{}, e
	}
	u, e := readPasskeyUser()
	if e != nil {
		return passkeyPublic{}, e
	}
	req, _ := http.NewRequest(http.MethodPost, origin+"/approval/"+id+"/finish", strings.NewReader(blob))
	req.Header.Set("Content-Type", "application/json")
	cred, e := rp.FinishLogin(u, p.Data, req)
	if e != nil {
		return passkeyPublic{}, errors.New("WebAuthn signature, origin or user verification failed")
	}
	updated := false
	for i := range u.Credentials {
		if bytes.Equal(u.Credentials[i].ID, cred.ID) {
			u.Credentials[i] = *cred
			updated = true
			break
		}
	}
	if !updated {
		return passkeyPublic{}, errors.New("passkey credential not registered")
	}
	if e = writeRootOnly(passkeyStoreFile, u, false); e != nil {
		return passkeyPublic{}, e
	}
	if e = writeRootOnly(connectorGrantPath(id), connectorGrant{ID: id, Binding: p.LiveSHA, AuthorizedAt: time.Now().UTC()}, true); e != nil {
		return passkeyPublic{}, errors.New("connector authorization already confirmed")
	}
	_ = os.Remove(passkeySessionPath(id))
	return passkeyPublic{PlanVersion: p.PlanVersion, TaskID: id, State: "authorized", Origin: origin, Scope: connectorScope}, nil
}

// connectorConsume lets the controller turn one fresh approval of exactly
// this binding into an authorization code, once.
func connectorConsume(id, binding string) (passkeyPublic, error) {
	if !validHex(id, 32) || !validHash(binding) {
		return passkeyPublic{}, errors.New("invalid connector consume")
	}
	lock, e := openMutationLock(filepath.Join(taskRoot, "connector.lock"))
	if e != nil {
		return passkeyPublic{}, e
	}
	defer lock.Close()
	raw, _, e := readFixedRegular(connectorGrantPath(id))
	if e != nil {
		return passkeyPublic{}, errors.New("connector authorization not confirmed")
	}
	var g connectorGrant
	if json.Unmarshal(raw, &g) != nil || g.ID != id || g.Binding != binding {
		return passkeyPublic{}, errors.New("connector authorization binding mismatch")
	}
	if g.Consumed || time.Since(g.AuthorizedAt) > connectorGrantTTL {
		return passkeyPublic{}, errors.New("connector authorization used or expired")
	}
	g.Consumed = true
	if e = writeRootOnly(connectorGrantPath(id), g, false); e != nil {
		return passkeyPublic{}, e
	}
	return passkeyPublic{TaskID: id, State: "consumed", Scope: connectorScope}, nil
}
