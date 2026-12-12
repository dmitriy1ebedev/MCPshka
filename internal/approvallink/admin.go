package approvallink

import (
	"encoding/json"
	"path/filepath"
	"sort"
	"time"
)

type AdminChallenge struct {
	Owner       string    `json:"owner"`
	Purpose     string    `json:"purpose,omitempty"`
	ExpiresAt   time.Time `json:"expires_at"`
	ApprovalURL string    `json:"approval_url"`
}

func ActiveAdmin(dir, scope, policy string, generation int64, now time.Time, read func(string, int) ([]byte, error)) []AdminChallenge {
	names, _ := filepath.Glob(filepath.Join(dir, "passkey-*.json"))
	active := []AdminChallenge{}
	for _, name := range names {
		raw, err := read(name, 65536)
		if err != nil {
			continue
		}
		var p struct {
			session
			Owner      string `json:"owner"`
			Policy     string `json:"policy"`
			Purpose    string `json:"purpose"`
			Generation int64  `json:"generation"`
		}
		if json.Unmarshal(raw, &p) != nil || !hex(p.ID, 32) || filepath.Base(name) != "passkey-"+p.ID+".json" ||
			p.Scope != scope || p.Policy != policy || p.Generation != generation || p.Cancelled || !now.Before(p.ExpiresAt) {
			continue
		}
		active = append(active, AdminChallenge{Owner: p.Owner, Purpose: p.Purpose, ExpiresAt: p.ExpiresAt, ApprovalURL: "/approval/" + p.ID})
	}
	sort.SliceStable(active, func(i, j int) bool { return active[i].ExpiresAt.Before(active[j].ExpiresAt) })
	return active
}
