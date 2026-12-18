package cardlane

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"mcpshka/internal/cardlane/train"
	"mcpshka/internal/issues"
	"mcpshka/internal/releasequeue"
	"mcpshka/internal/roadmapitem"
)

func TestGreenTrainClosesLinkedRoadmapAndAcceptsFixedCards(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "ROADMAP.md")
	if err := os.WriteFile(file, []byte("# Roadmap\n\n## P1 — Train\n- [ ] **P1.1. Linked**\n- [ ] **P1.2. Unrelated**\n- [ ] **P1.3. Linked by anchor**\n"), 0600); err != nil {
		t.Fatal(err)
	}
	store := issues.NewStore(filepath.Join(dir, "issues.json"))
	i, err := store.Create(issues.NewIssue{Title: "Green train", Priority: "P1", Body: "ROADMAP: P1.1\nSee [proof](ROADMAP.md#P1.3)."}, "owner")
	if err != nil {
		t.Fatal(err)
	}
	sha := strings.Repeat("a", 40)
	_, err = store.Update(i.ID, issues.Patch{Status: issues.Fixed, Commit: sha, Release: "0.19.1"}, "owner")
	if err != nil {
		t.Fatal(err)
	}
	r := train.Run{ID: "test", Owner: "owner", Version: "0.20.0", Stage: "ACCEPT", Cards: []train.Card{{ID: i.ID, Commit: sha, Version: "0.19.1"}}}
	now := time.Now()
	closeItems := func(ids []string, note string) (roadmapitem.CloseResult, error) {
		return closeTrainRoadmap(file, nil, ids, note, r.ID)
	}
	if err = acceptTrain(now, &r, store, closeItems); err == nil {
		t.Fatal("closed without train job")
	}
	r.Evidence = "job:green"
	for range 2 {
		if err = acceptTrain(now, &r, store, closeItems); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(file)
	if err != nil || strings.Count(string(raw), "[x]") != 2 || strings.Count(string(raw), r.Evidence) != 2 || !strings.Contains(string(raw), "- [ ] **P1.2.") {
		t.Fatalf("%s %v", raw, err)
	}
	i, err = store.Get(i.ID)
	if err != nil || i.Status != issues.Closed || i.Acceptance == nil || i.Acceptance.Evidence != r.Evidence || r.Stage != "GREEN" {
		t.Fatalf("%+v %v", i, err)
	}
}

func TestTrainFindsShardFailurePackages(t *testing.T) {
	out := "FAILED: shard 2 on module (mcpshka/internal/jobs, mcpshka/internal/tools/cardlane): FAIL\nFAIL\tmcpshka/internal/jobs\t0.2s\nFAIL\tmcpshka/../unsafe"
	if got := failedPackages(out); !reflect.DeepEqual(got, []string{"./internal/jobs", "./internal/tools/cardlane"}) {
		t.Fatal(got)
	}
}

func TestVerifiedRevertReopensOnlyItsCardAndRetries(t *testing.T) {
	store := issues.NewStore(filepath.Join(t.TempDir(), "issues.json"))
	first, err := store.Create(issues.NewIssue{Title: "Regression", Priority: "P1", Body: "Caused a test failure."}, "owner")
	if err != nil {
		t.Fatal(err)
	}
	second, err := store.Create(issues.NewIssue{Title: "Working card", Priority: "P1", Body: "Passed its tests."}, "owner")
	if err != nil {
		t.Fatal(err)
	}
	old, inverse := strings.Repeat("a", 40), strings.Repeat("b", 40)
	if err = store.MarkCardInstalled(first.ID, inverse, "0.19.3", "owner"); err != nil {
		t.Fatal(err)
	}
	if err = store.MarkCardInstalled(second.ID, old, "0.19.2", "owner"); err != nil {
		t.Fatal(err)
	}
	r := train.Run{
		Owner: "owner", Version: "0.20.0", Stage: "RECOVER",
		Culprit:  train.Card{ID: first.ID, Version: "0.19.1", Commit: old},
		Recovery: "0.19.3", RecoveryCommit: old, Packages: []string{"./internal/jobs"},
	}
	worker := Train{Issues: func() *issues.Store { return store }}
	now := time.Now().Truncate(time.Second)
	if err = worker.recover(context.Background(), now, &r, []releasequeue.Item{{Version: r.Recovery, Code: old, Card: first.ID, Stage: "DONE"}}); err != nil {
		t.Fatal(err)
	}
	a, err := store.Get(first.ID)
	if err != nil || a.Status != issues.InProgress || !strings.Contains(a.History[len(a.History)-1].Note, "./internal/jobs") {
		t.Fatalf("%+v %v", a, err)
	}
	b, err := store.Get(second.ID)
	if err != nil || b.Status != issues.Fixed {
		t.Fatalf("%+v %v", b, err)
	}
	if r.Stage != "QUEUED" || !r.Excludes(train.Card{ID: first.ID, Version: "0.19.3"}) || r.Excludes(train.Card{ID: first.ID, Version: "0.19.4"}) || len(r.Events) != 2 || !r.Events[0].At.Equal(now) {
		t.Fatalf("%+v", r)
	}
}
