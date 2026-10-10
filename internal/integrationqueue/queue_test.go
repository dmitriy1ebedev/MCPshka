package integrationqueue

import (
	"fmt"
	"strings"
	"sync"
	"testing"
)

func TestParallelProducersAndSerialIntegrator(t *testing.T) {
	q := new(Queue)
	var wg sync.WaitGroup
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id := fmt.Sprintf("task-%02d", i)
			commit := strings.Repeat("a", 39) + string("0123456789abcdef"[i%16])
			if err := q.Enqueue(id, "chatgpt/task-"+id, commit); err != nil {
				t.Error(err)
				return
			}
			if err := q.Validate(id, commit); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	if len(q.Snapshot()) != 30 {
		t.Fatal("missing producers")
	}
	item, err := q.Claim()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = q.Claim(); err == nil {
		t.Fatal("concurrent integrator admitted")
	}
	if err = q.Complete(item.ID, item.Commit, true); err != nil {
		t.Fatal(err)
	}
	if _, err = q.Claim(); err != nil {
		t.Fatal(err)
	}
}
func TestFailClosedTransitions(t *testing.T) {
	q := new(Queue)
	commit := strings.Repeat("a", 40)
	if err := q.Enqueue("id", "branch", commit); err != nil {
		t.Fatal(err)
	}
	if err := q.Enqueue("id", "branch", commit); err != nil {
		t.Fatal(err)
	}
	if err := q.Enqueue("id", "other", commit); err == nil {
		t.Fatal("id conflict accepted")
	}
	if err := q.Validate("id", strings.Repeat("b", 40)); err == nil {
		t.Fatal("wrong commit accepted")
	}
	if _, err := q.Claim(); err == nil {
		t.Fatal("unvalidated claim accepted")
	}
	if err := q.Validate("id", commit); err != nil {
		t.Fatal(err)
	}
	item, err := q.Claim()
	if err != nil {
		t.Fatal(err)
	}
	if err = q.Complete(item.ID, strings.Repeat("b", 40), true); err == nil {
		t.Fatal("wrong completion accepted")
	}
	if err = q.Complete(item.ID, item.Commit, false); err != nil {
		t.Fatal(err)
	}
	if _, err = q.Claim(); err == nil {
		t.Fatal("failed item claimed")
	}
}
func TestInvalidBranchAndCommit(t *testing.T) {
	q := new(Queue)
	for _, b := range []string{"../evil", "-flag", "branch with spaces", "a/../b", "a//b", "a.lock", "main", "HEAD", "a/"} {
		if err := q.Enqueue("x", b, strings.Repeat("a", 40)); err == nil {
			t.Fatalf("accepted %q", b)
		}
	}
	if err := q.Enqueue("x", "valid", "HEAD"); err == nil {
		t.Fatal("symbolic commit accepted")
	}
}
