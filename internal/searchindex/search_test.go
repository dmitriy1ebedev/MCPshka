package searchindex

import (
	"context"
	"errors"
	"testing"
)

type fixture []Record

func (f fixture) Snapshot(_ context.Context, _ int) ([]Record, error) { return f, nil }
func TestBoundedSearch(t *testing.T) {
	f := fixture{{ID: "b", Text: "network route", Source: "diag", Kind: "incident", Project: "lane"}, {ID: "a", Text: "network network route", Source: "audit", Kind: "incident", Project: "lane"}, {ID: "c", Text: "network", Source: "audit", Superseded: true}, {ID: "d", Text: "network", Source: ""}}
	hits, err := Search(context.Background(), f, Query{Text: "NETWORK", Kind: "incident", Project: "lane", Limit: 1}, 4)
	if err != nil || len(hits) != 1 || hits[0].Record.ID != "a" {
		t.Fatalf("hits=%+v err=%v", hits, err)
	}
}
func TestLimitsAndCancellation(t *testing.T) {
	f := fixture{{ID: "a", Source: "x", Text: "ok"}}
	for _, q := range []Query{{Limit: 0}, {Limit: 101}} {
		if _, err := Search(context.Background(), f, q, 2); !errors.Is(err, ErrInvalidLimit) {
			t.Fatal(err)
		}
	}
	if _, err := Search(context.Background(), f, Query{Limit: 1}, 0); !errors.Is(err, ErrInvalidBudget) {
		t.Fatal(err)
	}
	if _, err := Search(context.Background(), nil, Query{Limit: 1}, 2); !errors.Is(err, ErrNoSource) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Search(ctx, f, Query{Limit: 1}, 2); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
func TestScanBudget(t *testing.T) {
	f := fixture{{ID: "a", Source: "x", Text: "miss"}, {ID: "b", Source: "x", Text: "hit"}}
	hits, err := Search(context.Background(), f, Query{Text: "hit", Limit: 2}, 1)
	if err != nil || len(hits) != 0 {
		t.Fatalf("%+v %v", hits, err)
	}
}
