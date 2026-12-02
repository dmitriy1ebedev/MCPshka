package memory

import "testing"

func TestTitleMarksSeparateVersionedFacts(t *testing.T) {
	if titleMarks("Автовыпуск 0.20.0: остановлен") == titleMarks("Автовыпуск 0.19.10: остановлен") {
		t.Fatal("different versions must not share marks")
	}
	if titleMarks("Канон BE900") != titleMarks("BE900 канон") {
		t.Fatal("same marks in another order must match")
	}
	if titleMarks("Правило выпуска") != "" {
		t.Fatal("plain title has no marks")
	}
}
