package releasequeue

import (
	"testing"
	"time"
)

func TestStepTimingRecordsStagesAndSteps(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 14, 0, 0, 0, time.UTC)
	it := &Item{
		CreatedAt: t0,
	}

	it.move(t0, "SHIP", "integration_ship x")
	prior := it.Detail
	it.Detail = "CI_RUNNING: table"
	it.noteStep(t0.Add(10*time.Minute), prior)

	prior = it.Detail
	it.Detail = "CI_RUNNING: table2"
	it.noteStep(t0.Add(11*time.Minute), prior) // no new record expected

	prior = it.Detail
	it.Detail = "TEST_LAUNCHED: sealed"
	it.noteStep(t0.Add(30*time.Minute), prior)

	it.move(t0.Add(40*time.Minute), "BUILD", "main published")

	stages := make([]string, len(it.CardStages))
	for i, cs := range it.CardStages {
		stages[i] = cs.Stage
	}
	expectedStages := []string{"SHIP", "SHIP/CI_RUNNING", "SHIP/TEST_LAUNCHED", "BUILD"}
	if !equalStrings(stages, expectedStages) {
		t.Fatalf("Expected stages %v but got %v", expectedStages, stages)
	}

	testLaunchedIndex := -1
	buildIndex := -1
	for i, cs := range it.CardStages {
		if cs.Stage == "SHIP/TEST_LAUNCHED" {
			testLaunchedIndex = i
		} else if cs.Stage == "BUILD" {
			buildIndex = i
		}
	}
	if testLaunchedIndex < 0 || buildIndex < 0 {
		t.Fatalf("Could not find SHIP/TEST_LAUNCHED or BUILD in card stages")
	}

	if it.CardStages[testLaunchedIndex].PreviousStageSeconds != 1200 {
		t.Errorf("Expected PreviousStageSeconds to be 1200 but was %d",
			it.CardStages[testLaunchedIndex].PreviousStageSeconds)
	}

	if it.CardStages[buildIndex].ElapsedSeconds != 2400 {
		t.Errorf("Expected ElapsedSeconds to be 2400 but was %d",
			it.CardStages[buildIndex].ElapsedSeconds)
	}
}

// Helper function to compare two slices of strings
func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestDetailStep(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"CI_RUNNING: x", "CI_RUNNING"},
		{"main published; x", ""},
		{"waiting for x: y", ""},
	}

	for _, tt := range tests {
		actual := detailStep(tt.input)
		if actual != tt.expected {
			t.Errorf("detailStep(%q): expected %q, got %q", tt.input, tt.expected, actual)
		}
	}
}
