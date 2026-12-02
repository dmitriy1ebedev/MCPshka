package capabilities

import (
	"reflect"
	"testing"
)

func TestSkeletonArgs(t *testing.T) {
	tests := []struct {
		name     string
		schema   map[string]any
		expected map[string]any
	}{
		{
			name: "no required",
			schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"name": map[string]any{"type": "string"},
				},
			},
			expected: nil,
		},
		{
			name: "simple required",
			schema: map[string]any{
				"type":     "object",
				"required": []any{"name", "age"},
				"properties": map[string]any{
					"name": map[string]any{"type": "string"},
					"age":  map[string]any{"type": "integer"},
				},
			},
			expected: map[string]any{
				"name": "<string>",
				"age":  "<integer>",
			},
		},
		{
			name: "array type with null",
			schema: map[string]any{
				"type":     "object",
				"required": []any{"email"},
				"properties": map[string]any{
					"email": map[string]any{"type": []any{"null", "string"}},
				},
			},
			expected: map[string]any{
				"email": "<string>",
			},
		},
		{
			name: "enum value",
			schema: map[string]any{
				"type":     "object",
				"required": []any{"status"},
				"properties": map[string]any{
					"status": map[string]any{
						"type": "string",
						"enum": []any{"active", "inactive"},
					},
				},
			},
			expected: map[string]any{
				"status": "active",
			},
		},
		{
			name: "no type field",
			schema: map[string]any{
				"type":     "object",
				"required": []any{"data"},
				"properties": map[string]any{
					"data": map[string]any{},
				},
			},
			expected: map[string]any{
				"data": "<value>",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := SkeletonArgs(tt.schema)
			if !reflect.DeepEqual(result, tt.expected) {
				t.Errorf("SkeletonArgs() = %v, want %v", result, tt.expected)
			}
		})
	}
}
