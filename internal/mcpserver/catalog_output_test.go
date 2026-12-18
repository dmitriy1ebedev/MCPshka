package mcpserver

import (
	"compress/gzip"
	"encoding/json"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
)

type outputConstraint struct {
	Required []string `json:"required"`
	Closed   bool     `json:"closed"`
}

func TestCatalogOutputSchemasExpand(t *testing.T) {
	// This fixture projects the output constraints from the immutable 0.24.1
	// tools/list snapshot (41a90b64). It stays pinned when the current snapshot changes.
	file, err := os.Open("testdata/output_constraints.0.24.1.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	reader, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	var previous struct {
		SnapshotSHA256 string                                 `json:"snapshot_sha256"`
		Tools          map[string]map[string]outputConstraint `json:"tools"`
	}
	if err := json.NewDecoder(reader).Decode(&previous); err != nil {
		t.Fatal(err)
	}
	if len(previous.Tools) != 341 || previous.SnapshotSHA256 != "a22c5b12a77603ad0ad19008a9f23eb2e076f19c8625c4756ddf2eee5b781b2c" {
		t.Fatal("expected constraints from the 0.24.1 tools/list snapshot")
	}
	currentFile, err := os.Open("testdata/tools_list.snapshot.json")
	if err != nil {
		t.Fatal(err)
	}
	defer currentFile.Close()
	var current []struct {
		Name   string         `json:"name"`
		Output map[string]any `json:"outputSchema"`
	}
	if err := json.NewDecoder(currentFile).Decode(&current); err != nil {
		t.Fatal(err)
	}
	for _, tool := range current {
		walkOutputSchema(tool.Output, "", func(path string, schema map[string]any) {
			old := previous.Tools[tool.Name][path]
			if required, exists := schema["required"]; exists {
				for _, field := range required.([]any) {
					if !slices.Contains(old.Required, field.(string)) {
						t.Errorf("%s%s newly requires %q", tool.Name, path, field)
					}
				}
				t.Errorf("%s%s declares required", tool.Name, path)
			}
			if schema["additionalProperties"] == false {
				if !old.Closed {
					t.Errorf("%s%s newly rejects additional properties", tool.Name, path)
				}
				t.Errorf("%s%s rejects additional properties", tool.Name, path)
			}
		})
	}
}

func walkOutputSchema(value any, path string, visit func(string, map[string]any)) {
	switch node := value.(type) {
	case map[string]any:
		visit(path, node)
		for _, key := range []string{"properties", "patternProperties", "$defs", "definitions", "dependentSchemas", "dependencies"} {
			children, _ := node[key].(map[string]any)
			for name, child := range children {
				escaped := strings.NewReplacer("~", "~0", "/", "~1").Replace(name)
				walkOutputSchema(child, path+"/"+key+"/"+escaped, visit)
			}
		}
		for _, key := range []string{"items", "prefixItems", "allOf", "anyOf", "oneOf", "not", "if", "then", "else", "contains", "additionalItems", "additionalProperties", "propertyNames", "unevaluatedItems", "unevaluatedProperties", "contentSchema"} {
			walkOutputSchema(node[key], path+"/"+key, visit)
		}
	case []any:
		for i, child := range node {
			walkOutputSchema(child, path+"/"+strconv.Itoa(i), visit)
		}
	}
}
