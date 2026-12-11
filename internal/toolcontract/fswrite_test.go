package toolcontract

import "testing"

func TestFSWriteContentAliases(t *testing.T) {
	in := FSWriteInput{Path: "a", Text: "привет"}
	if err := in.Normalize(); err != nil || in.ContentBase64 != "0L/RgNC40LLQtdGC" {
		t.Fatalf("text: %+v %v", in, err)
	}
	in = FSWriteInput{Path: "a", Base64: "eA=="}
	if err := in.Normalize(); err != nil || in.ContentBase64 != "eA==" {
		t.Fatalf("base64: %+v %v", in, err)
	}
	in = FSWriteInput{Path: "a", Base64: "eA==", Text: "x"}
	if in.Normalize() == nil {
		t.Fatal("two content fields accepted")
	}
	in = FSWriteInput{Path: "a", ExpectedSHA256: "00"}
	if in.Normalize() == nil {
		t.Fatal("empty content would truncate an existing file")
	}
	in = FSWriteInput{Path: "new"}
	if in.Normalize() != nil {
		t.Fatal("empty new file refused")
	}
}
