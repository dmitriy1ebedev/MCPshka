package cardlane

import "testing"

func TestCardExit(t *testing.T) {
	for body, want := range map[string]string{
		"Описание\n\n## Exit\n- тест проходит\n\n## План\nтекст": "- тест проходит",
		"**Exit:** тест проходит":                                "тест проходит",
		"Обычный текст":                                          "",
	} {
		if got := cardExit(body); got != want {
			t.Errorf("cardExit(%q) = %q, want %q", body, got, want)
		}
	}
}
