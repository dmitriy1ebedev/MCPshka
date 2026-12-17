package releasetools

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"mcpshka/internal/idempotency"
)

func TestDeploymentReservationIsStableAndNativeGateCompatible(t *testing.T) {
	receipt := idempotency.Status{Operation: ReservedDeployOperation, StartedAt: time.UnixMilli(1792159092900), Fingerprint: strings.Repeat("a", 64)}
	id, err := ReservedDeploymentID("once", receipt)
	if err != nil || !regexp.MustCompile(`^[0-9]{13}-[a-f0-9]{12}$`).MatchString(id) {
		t.Fatalf("identity=%s err=%v", id, err)
	}
	again, err := ReservedDeploymentID(" once ", receipt)
	if err != nil || again != id {
		t.Fatal("canonical retry key changed reservation")
	}
	other, _ := ReservedDeploymentID("other", receipt)
	if other == id {
		t.Fatal("different retry key reused identity")
	}
	receipt.Operation = "project_deploy"
	if _, err := ReservedDeploymentID("once", receipt); err == nil {
		t.Fatal("guessed legacy random deployment ID")
	}
}
