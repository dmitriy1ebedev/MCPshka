package tooldef

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sync"

	"github.com/google/jsonschema-go/jsonschema"
)

var RawJSONSchemas = map[reflect.Type]*jsonschema.Schema{reflect.TypeFor[json.RawMessage](): {}}

// Keep stable pointers so SDK schema resolution can be shared across servers.
var outputSchemas sync.Map // reflect.Type -> *jsonschema.Schema

func Schema[T any](provided any, input bool) any {
	if provided != nil {
		if input {
			return provided
		}
		return openOutputSchema(provided)
	}
	t := reflect.TypeFor[T]()
	if t == reflect.TypeFor[any]() {
		if input {
			return &jsonschema.Schema{Type: "object"}
		}
		return nil
	}
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if !input {
		if cached, ok := outputSchemas.Load(t); ok {
			return cached
		}
	}
	s, err := jsonschema.ForType(t, &jsonschema.ForOptions{TypeSchemas: RawJSONSchemas})
	if err != nil {
		panic(fmt.Errorf("capability schema %v: %w", t, err))
	}
	if input {
		return s
	}
	cached, _ := outputSchemas.LoadOrStore(t, openOutputSchema(s))
	return cached
}

func openOutputSchema(schema any) *jsonschema.Schema {
	raw, err := json.Marshal(schema)
	if err != nil {
		panic(err)
	}
	var document any
	if err := json.Unmarshal(raw, &document); err != nil {
		panic(err)
	}
	removeOutputConstraints(document)
	raw, err = json.Marshal(document)
	if err != nil {
		panic(err)
	}
	var open jsonschema.Schema
	if err := json.Unmarshal(raw, &open); err != nil {
		panic(err)
	}
	return &open
}

func removeOutputConstraints(value any) {
	switch node := value.(type) {
	case map[string]any:
		delete(node, "required")
		if node["additionalProperties"] == false {
			delete(node, "additionalProperties")
		}
		for _, key := range []string{"properties", "patternProperties", "$defs", "definitions", "dependentSchemas", "dependencies"} {
			children, _ := node[key].(map[string]any)
			for _, child := range children {
				removeOutputConstraints(child)
			}
		}
		for _, key := range []string{"items", "prefixItems", "allOf", "anyOf", "oneOf", "not", "if", "then", "else", "contains", "additionalItems", "additionalProperties", "propertyNames", "unevaluatedItems", "unevaluatedProperties", "contentSchema"} {
			removeOutputConstraints(node[key])
		}
	case []any:
		for _, child := range node {
			removeOutputConstraints(child)
		}
	}
}
