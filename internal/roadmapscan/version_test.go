package roadmapscan

import "testing"

const versionRoadmap = "# R\n\n## Версии — порядок работ\n\n### 0.19.8 — прошлое\n\n- [x] **OLD. сделано**\n\n### 0.19.9 — выпуск сам\n\n- [x] **AUTO. Площадки.** Exit: сам.\n- [ ] **SQLITE-LOAD. Тесты.**\n\n### 0.20.x — карточка сразу в бой\n\n- [ ] **M1. Версии 0.X.Y.**\n\n### 0.21.x: пусто\n\n## P1 — Фаза\n\n- [ ] P1.1 открыто\n"

func TestVersionBlocksComeBeforePhases(t *testing.T) {
	snap, err := Parse(versionRoadmap, "x")
	if err != nil {
		t.Fatal(err)
	}
	if snap.Next == nil || snap.Next.ID != "0.19.9" {
		t.Fatalf("next = %+v, want 0.19.9", snap.Next)
	}
	ids := map[string]bool{}
	for _, h := range Headings(versionRoadmap) {
		ids[h.ID] = h.Version
	}
	for _, id := range []string{"0.19.8", "0.19.9", "0.20.x", "0.21.x"} {
		if !ids[id] {
			t.Errorf("heading %s not a version block: %v", id, ids)
		}
	}
	if v, ok := ids["P1"]; !ok || v {
		t.Errorf("P1 = %v/%v, want a phase", v, ok)
	}
}

func TestFinishedVersionsFallBackToPhases(t *testing.T) {
	snap, err := Parse("## Версии\n\n### 0.19.9 — x\n\n- [x] A. a\n\n### 0.20.x — пусто\n\n## P2 — Фаза\n\n- [ ] P2.1 b\n", "x")
	if err != nil {
		t.Fatal(err)
	}
	if snap.Next == nil || snap.Next.ID != "P2" {
		t.Fatalf("next = %+v, want P2 (a version block without checkboxes is not work)", snap.Next)
	}
}

func TestVersionHeadingShapes(t *testing.T) {
	for line, want := range map[string]string{
		"### 0.19.9 — выпуск":   "0.19.9",
		"### 0.20.x — карточка": "0.20.x",
		"### 0.21.x: чистота":   "0.21.x",
		"### 0.19.9 - дефис":    "0.19.9",
		"## 0.19.9 — уровень 2": "",
		"### 0.19.9 без тире":   "",
		"### 1.0.0 — выпуск":    "1.0.0",
		"### 2.1.x — Engines":   "2.1.x",
	} {
		if got := SectionID(line); got != want {
			t.Errorf("SectionID(%q) = %q, want %q", line, got, want)
		}
	}
}

func TestVersionEntryID(t *testing.T) {
	for text, want := range map[string]string{
		"AUTO. Площадки по максимуму":   "AUTO",
		"SQLITE-LOAD. Тесты на sqlite":  "SQLITE-LOAD",
		"MCP-290, живая приёмка":        "MCP-290",
		"S5.FAST.6 Публичный CI":        "S5.FAST.6",
		"R8. Внешний CI на деле":        "R8",
		"G4. SQLite в раннере":          "G4",
		"Channel-плагин MCPshka":        "",
		"Реализовать durable workflow":  "",
		"Тесты на sqlite при load 1.5.": "",
	} {
		if got := VersionEntryID(text); got != want {
			t.Errorf("VersionEntryID(%q) = %q, want %q", text, got, want)
		}
	}
}
