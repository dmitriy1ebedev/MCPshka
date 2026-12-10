package projectlease

import "testing"

// Audit 07.12 (A-7): fs_write took the lease implicitly; the same agent's
// explicit acquire must get that lease back, another principal must not.
func TestHeldByPrincipalReturnsImplicitLease(t *testing.T) {
	s, root := heartbeatSQLiteService(t)
	token, err := s.principalToken(root, "first")
	if err != nil || token == "" {
		t.Fatalf("implicit lease: %v", err)
	}
	held, ok := s.HeldByPrincipal(root, "first")
	if !ok || held.Token != token || !held.AlreadyHeld || !held.Status.Held {
		t.Fatalf("same principal: %+v %v", held, ok)
	}
	if _, ok := s.HeldByPrincipal(root, "second"); ok {
		t.Fatal("another principal got the lease")
	}
	if _, ok := s.HeldByPrincipal(root, ""); ok {
		t.Fatal("anonymous caller got the lease")
	}
}
