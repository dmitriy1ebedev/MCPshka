package memory

import (
	"context"
	"testing"
)

// Audit 07.12: agents call memory_recall with {query} first; it must work.
func TestRecallAcceptsQueryAlias(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Write(ctx, Record{Kind: "fact", Title: "Подпись ярлыков", Body: "Ярлык подписывается через sign.shortcuty.app.", Questions: []string{"как подписать ярлык"}}); err != nil {
		t.Fatal(err)
	}
	out, err := RecallWith(ctx, func() (*Store, error) { return s, nil }, Query{QueryAlias: "как подписать ярлык"})
	if err != nil || len(out.Hits) != 1 {
		t.Fatalf("query alias: %+v %v", out, err)
	}
}
