package roadmapitem

import (
	"strings"
	"testing"
)

const versions = "# R\n\n## Версии\n\n### 0.19.9 — выпуск сам\n\n- [ ] **AUTO. Площадки.** Exit: выпуск проходит сам.\n- [ ] **SQLITE-LOAD. Тесты.**\n- [ ] **MCP-290, живая приёмка**\n- [ ] Без имени\n\n### 0.20.x — дальше\n\n- [ ] **M1. Версии.**\n\n## P7 — Фаза\n\n- [ ] P7.7 открыто\n"

func TestNextTakesTheFirstReleaseBlock(t *testing.T) {
	o, err := Next(versions)
	if err != nil {
		t.Fatal(err)
	}
	if o.Phase != "0.19.9" || o.Item == nil || o.Item.ID != "AUTO" || o.Item.Exit != "выпуск проходит сам." {
		t.Fatalf("want 0.19.9/AUTO, got %+v item %+v", o, o.Item)
	}
	if strings.Join(o.AlsoOpen, ",") != "SQLITE-LOAD,MCP-290,0.19.9.4" {
		t.Fatalf("also open %v", o.AlsoOpen)
	}
}

func TestCloseNamesReleaseBlockItems(t *testing.T) {
	out, closed, _, err := Close(versions, []string{"SQLITE-LOAD"}, "30.11.2026", "job:x")
	if err != nil || len(closed) != 1 {
		t.Fatalf("%v %v", closed, err)
	}
	if !strings.Contains(out, "- [x] **SQLITE-LOAD. Тесты.**") || !strings.Contains(out, "- [ ] **AUTO.") {
		t.Fatalf("wrong flip:\n%s", out)
	}
	o, err := Next(out)
	if err != nil || o.Item.ID != "AUTO" || o.Progress != "1/4" {
		t.Fatalf("after close: %+v %v", o, err)
	}
}
