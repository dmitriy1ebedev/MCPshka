package capabilities

import (
	"strings"
	"testing"
)

// Audit 07.12: a lexical hit (knowledge_import_chat on «Google Drive») must
// not come with an order to call it now.
func TestLexicalNextCallIsNotAnOrder(t *testing.T) {
	lex := nextCall(CapabilityCandidate{Name: "knowledge_import_chat", Confidence: "lexical"})
	if strings.Contains(lex.Note, "Make this call now") || !strings.Contains(lex.Note, "Word match only") {
		t.Fatalf("lexical note: %q", lex.Note)
	}
	exact := nextCall(CapabilityCandidate{Name: "storage_connect", Confidence: "exact_name"})
	if !strings.Contains(exact.Note, "Make this call now") {
		t.Fatalf("exact note: %q", exact.Note)
	}
}
