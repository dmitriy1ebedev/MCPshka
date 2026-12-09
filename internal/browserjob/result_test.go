package browserjob

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mcpshka/internal/browser"
	"mcpshka/internal/trust"
)

func TestResultRoundTripDoesNotReplayOrRebind(t *testing.T) {
	dir := privateBrowserFixture(t)
	pin := strings.Repeat("a", 64)
	res := browser.Result{ID: transportID, State: "done", Trust: trust.Untrusted, Text: "read only"}
	if err := writeResult(dir, transportID, pin, res); err != nil {
		t.Fatal(err)
	}
	res.Text = "modified"
	if err := writeResult(dir, transportID, pin, res); err == nil {
		t.Fatal("duplicate write replaced the published result")
	}
	if _, err := readResult(dir, transportID, strings.Repeat("b", 64)); err == nil {
		t.Fatal("wrong digest accepted")
	}
	got, err := readResult(dir, transportID, pin)
	if err != nil || got.Text != "read only" || got.Trust != trust.Untrusted {
		t.Fatalf("readResult = %+v, %v", got, err)
	}
}

func TestResultRejectsOversizeAndWrongIdentity(t *testing.T) {
	dir := privateBrowserFixture(t)
	pin := strings.Repeat("a", 64)
	res := browser.Result{ID: transportID, State: "done", Trust: trust.Untrusted, Text: strings.Repeat("a", MaxResultBytes+1)}
	if err := writeResult(dir, transportID, pin, res); err == nil {
		t.Fatal("oversize result accepted")
	}
	if _, err := os.Stat(filepath.Join(dir, transportID+".json")); !os.IsNotExist(err) {
		t.Fatalf("oversize result was published: %v", err)
	}
	res.Text = ""
	if err := writeResult(dir, "aaaaaaaaaaaaaaaa", pin, res); err == nil {
		t.Fatal("foreign result identity accepted")
	}
}

func TestResultRejectsSymlink(t *testing.T) {
	dir := privateBrowserFixture(t)
	pin := strings.Repeat("a", 64)
	resultPath := filepath.Join(dir, transportID+".json")
	target := filepath.Join(dir, "other")
	res := browser.Result{ID: transportID, State: "done", Trust: trust.Untrusted}
	if err := writeResult(dir, transportID, pin, res); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(resultPath, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, resultPath); err != nil {
		t.Fatal(err)
	}
	if _, err := readResult(dir, transportID, pin); err == nil {
		t.Fatal("followed a result symlink")
	}
}
