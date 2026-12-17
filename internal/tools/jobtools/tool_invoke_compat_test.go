package jobtools

import (
	"testing"

	"mcpshka/internal/toolcontract"
)

func TestToolInvokeCompatRequestParsing(t *testing.T) {
	for _, bad := range []toolcontract.ExecStartInput{
		{Args: []string{"tool-invoke"}},
		{Args: []string{"tool-invoke", "x", "{}", "extra"}},
		{Args: []string{"guide", "a", "b"}},
		{Args: []string{"resolve"}},
		{Args: []string{"tool-invoke", "x"}, Env: map[string]string{"A": "b"}},
		{Args: []string{"tool-invoke", "x"}, LeaseToken: "t"},
	} {
		if _, err := toolInvokeCompatRequest(bad); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	got, err := toolInvokeCompatRequest(toolcontract.ExecStartInput{Args: []string{"tool-invoke", "agent_task_status", `{"id":"3a192659e7736268"}`}})
	if err != nil || got.Name != "agent_task_status" || got.Arguments["id"] != "3a192659e7736268" {
		t.Fatal(got, err)
	}
}
