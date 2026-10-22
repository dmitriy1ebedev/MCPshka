package browser

import (
	"strings"
	"testing"
)

func TestSpecStaysOnItsSite(t *testing.T) {
	ok := Spec{ID: "0123456789abcdef", Site: "gitverse.ru", Steps: []Step{{Action: "goto", URL: "https://gitverse.ru/x"}, {Action: "goto", URL: "https://api.gitverse.ru/"}, {Action: "click", Selector: "button"}, {Action: "text"}, {Action: "screenshot"}}}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []Spec{
		{Site: "GitVerse.ru", Steps: ok.Steps},
		{Site: "localhost", Steps: ok.Steps},
		{Site: "gitverse.ru", Steps: []Step{{Action: "goto", URL: "http://gitverse.ru/"}}},
		{Site: "gitverse.ru", Steps: []Step{{Action: "goto", URL: "https://evilgitverse.ru/"}}},
		{Site: "gitverse.ru", Steps: []Step{{Action: "goto", URL: "https://user@gitverse.ru/"}}},
		{Site: "gitverse.ru", Steps: []Step{{Action: "click"}}},
		{Site: "gitverse.ru", Steps: []Step{{Action: "eval", Text: "1"}}},
		{Site: "gitverse.ru", Steps: []Step{{Action: "wait", Selector: "a", TimeoutMS: 120000}}},
		{Site: "gitverse.ru"},
	} {
		if bad.Validate() == nil {
			t.Fatal("accepted", bad)
		}
	}
	if OnSite("https://gitverse.ru.evil.com/", "gitverse.ru") || !OnSite("https://x.gitverse.ru/a", "gitverse.ru") {
		t.Fatal("site match")
	}
	if ValidID("../x") || !ValidID(strings.Repeat("a", 16)) {
		t.Fatal("run id")
	}
}
