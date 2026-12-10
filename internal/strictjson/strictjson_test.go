package strictjson

import "testing"

func TestDecodeFieldsRequiresExactFieldSpelling(t *testing.T) {
	var r struct {
		A string `json:"a"`
	}
	if err := DecodeFields([]byte(`{"a":"x"}`), &r, []string{"a"}); err != nil || r.A != "x" {
		t.Fatal(r, err)
	}
	if err := DecodeFields([]byte(`{"A":"x"}`), &r, []string{"a"}); err == nil {
		t.Fatal("case-insensitive field accepted")
	}
}

func TestDecodeUniqueRefusesDuplicatesExtraAndMissing(t *testing.T) {
	type rec struct {
		A string `json:"a"`
		B int    `json:"b"`
	}
	var r rec
	if err := DecodeUnique([]byte(`{"a":"x","b":1}`), &r, 2); err != nil || r.A != "x" || r.B != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	for _, raw := range []string{`{"a":"x","a":"y","b":1}`, `{"a":"x"}`, `{"a":"x","b":1,"c":2}`, `{"a":"x","b":1}{}`, `[]`, ``} {
		if err := DecodeUnique([]byte(raw), &r, 2); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}
