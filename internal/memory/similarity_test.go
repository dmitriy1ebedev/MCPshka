package memory

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestSemanticOptimizeHistory(t *testing.T) {
	ctx := context.Background()
	s := store(t)
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	now := start
	s.now = func() time.Time { return now }
	write := func(kind, title, tail string) Record {
		t.Helper()
		now = now.Add(time.Hour)
		r, _, err := s.Write(ctx, Record{Kind: kind, Title: title, Body: "Orchard irrigation controller opens the greenhouse valve when the soil moisture sensor detects dry compost. The controller enforces pressure limits, restores settings after power failure, reports temperature to the dashboard and tests solenoid relay connections " + tail, Tags: []string{"orchard"}})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	a := write("note", "Orchard irrigation controller greenhouse valve calibration A", "before sunrise")
	b := write("note", "Orchard irrigation controller greenhouse valve calibration B", "at dawn")
	primary := write("note", "Orchard irrigation controller greenhouse valve calibration C", "before dawn")
	other := write("lesson", "Orchard irrigation controller greenhouse valve calibration C", "before dawn")
	past := now
	now = now.Add(time.Hour)
	report, err := s.AuditAt(ctx, 0.55)
	if err != nil || !reflect.DeepEqual(report.SimilarGroups, [][]string{{primary.ID, b.ID, a.ID}}) || len(report.Plan) != 2 {
		t.Fatalf("audit groups = %v, plan = %v, err = %v", report.SimilarGroups, report.Plan, err)
	}
	repeated, err := s.AuditAt(ctx, 0.55)
	if err != nil || repeated.PlanSHA != report.PlanSHA {
		t.Fatal("plan is unstable", err)
	}
	strict, err := s.AuditAt(ctx, 1)
	if err != nil || len(strict.Plan) != 0 {
		t.Fatal("threshold did not exclude near matches", strict.Plan, err)
	}
	if _, err := s.Optimize(ctx, report.PlanSHA); err == nil {
		t.Fatal("accepted a different threshold")
	}
	before, err := s.control(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.OptimizeAt(ctx, report.PlanSHA, 0.55)
	if err != nil || res.Applied != 2 {
		t.Fatal(res, err)
	}
	checkRecall := func(at *time.Time, want int) {
		t.Helper()
		for _, q := range []Query{
			{Text: "orchard irrigation controller", Limit: 20, AsOf: at},
			{Tag: "orchard", Limit: 20, AsOf: at},
		} {
			hits, err := s.Recall(ctx, q)
			if err != nil || len(hits) != want {
				t.Fatalf("recall %+v = %v, err = %v", q, hits, err)
			}
		}
	}
	checkRecall(nil, 2)
	checkRecall(&past, 4)
	for _, r := range []Record{a, b, primary, other} {
		out, err := RecallWith(ctx, func() (*Store, error) { return s, nil }, Query{ID: r.ID})
		if err != nil || len(out.Hits) != 1 {
			t.Fatal(out, err)
		}
		got := out.Hits[0].Record
		if r.ID == a.ID || r.ID == b.ID {
			if got.ValidTo == nil || got.SupersededBy != primary.ID {
				t.Fatalf("missing history: %+v", got)
			}
		} else if got.ValidTo != nil {
			t.Fatalf("closed primary or other kind: %+v", got)
		}
	}
	after, err := s.control(ctx, nil)
	if err != nil || after.Fresh3 < before.Fresh3 {
		t.Fatal(before, after, err)
	}
	if _, err := s.Undo(ctx, res.Op); err != nil {
		t.Fatal(err)
	}
	checkRecall(nil, 4)
	for _, r := range []Record{a, b} {
		got, err := s.Get(ctx, r.ID)
		if err != nil || !reflect.DeepEqual(got, r) {
			t.Fatalf("undo: got %+v, want %+v (%v)", got, r, err)
		}
	}
}

func TestOptimizeRollsBackFreshnessRegression(t *testing.T) {
	ctx := context.Background()
	s := store(t)
	var own []Record
	for _, title := range []string{"влито альфа", "влито бета", "влито гамма", "влито архив"} {
		kind := "note"
		if strings.HasSuffix(title, "архив") {
			kind = "archive"
		}
		r, _, err := s.Write(ctx, Record{Kind: kind, Title: title, Body: "Редуктор оросительной заслонки вращается при калибровке датчика"})
		if err != nil {
			t.Fatal(err)
		}
		if kind == "note" {
			own = append(own, r)
		}
	}
	rep, err := s.Audit(ctx)
	if err != nil || len(rep.Plan) != 2 {
		t.Fatal(rep.Plan, err)
	}
	if _, err := s.Optimize(ctx, rep.PlanSHA); err == nil || !strings.Contains(err.Error(), "fresh@3") {
		t.Fatal("expected quality rejection", err)
	}
	for _, r := range own {
		got, err := s.Get(ctx, r.ID)
		if err != nil || got.ValidTo != nil || got.SupersededBy != "" {
			t.Fatal(got, err)
		}
	}
	if _, err := s.Undo(ctx, rep.PlanSHA[:12]); err == nil {
		t.Fatal("rejected plan left an undo entry")
	}
}

func TestSemanticGroupsRespectTransitiveConflict(t *testing.T) {
	s := store(t)
	now := time.Now()
	records := []auditRec{
		{id: "a", kind: "fact", title: "greenhouse valve pressure setting", body: "irrigation controller adjusts greenhouse valve pressure setting to 80", from: now},
		{id: "b", kind: "fact", title: "irrigation controller greenhouse", body: "irrigation controller adjusts greenhouse valve pressure setting", from: now},
		{id: "c", kind: "fact", title: "greenhouse valve pressure setting", body: "irrigation controller adjusts greenhouse valve pressure setting to 20", from: now},
	}
	clashes := map[[2]string]bool{}
	for _, c := range conflicts(records) {
		clashes[conflictKey(c.A, c.B)] = true
	}
	groups, err := s.similarGroups(context.Background(), records, 0.1, clashes)
	if err != nil || len(groups) != 1 || len(groups[0]) != 2 {
		t.Fatal(groups, err)
	}
	if clashes[conflictKey(groups[0][0].id, groups[0][1].id)] {
		t.Fatal("conflicting pair merged")
	}
}

func TestSimilarityFusesBM25AndVectors(t *testing.T) {
	a := similarityDoc{terms: []string{"valve"}, weights: map[string]float64{"valve": 1}}
	b := similarityDoc{terms: []string{"gate", "valve"}, weights: map[string]float64{"gate": 0.6, "valve": 0.8}}
	lexical := similarityScore(a, b)
	a.vector, b.vector = []float32{1, 0}, []float32{1, 0}
	if lexical != 0.8 || similarityScore(a, b) <= lexical {
		t.Fatal("parallel vectors did not strengthen the BM25 match")
	}
	b.vector = []float32{0, 1}
	if similarityScore(a, b) >= lexical {
		t.Fatal("orthogonal vectors did not weaken the BM25 match")
	}
}
