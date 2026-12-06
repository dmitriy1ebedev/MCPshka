package rootbroker

import "testing"

// R3 30.11: «продли Face ID» needed close → prepare → begin; a renewal
// challenge now binds to the exact active window it replaces.
func TestRenewalChallengeBindsToActiveWindow(t *testing.T) {
	active := AdminSession{ID: "a", Owner: "o", State: "active"}
	closed := AdminSession{ID: "a", Owner: "o", State: "closed"}
	expired := AdminSession{ID: "a", Owner: "o", State: "expired"}
	cases := []struct {
		name string
		p    passkeySession
		cur  AdminSession
		want bool
	}{
		{"fresh needs no window", passkeySession{Owner: "o"}, closed, true},
		{"fresh refused over active", passkeySession{Owner: "o"}, active, false},
		{"renewal of this window", passkeySession{Owner: "o", Renews: "a"}, active, true},
		{"renewal after explicit close", passkeySession{Owner: "o", Renews: "a"}, closed, false},
		{"renewal across natural expiry", passkeySession{Owner: "o", Renews: "a"}, expired, true},
		{"renewal of another window", passkeySession{Owner: "o", Renews: "b"}, active, false},
		{"renewal by another owner", passkeySession{Owner: "x", Renews: "a"}, active, false},
	}
	for _, c := range cases {
		if got := windowOpenFor(c.p, c.cur); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}
