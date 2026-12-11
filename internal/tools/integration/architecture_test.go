package integration

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"mcpshka/internal/distributedci"
)

func TestShipRejectsArchitectureBeforeCI(t *testing.T) {
	for _, found := range []bool{false, true} {
		in := IntegrationShipInput{Path: "/root/repos/mcpshka", Branch: "candidate", Commit: strings.Repeat("a", 40), AdminSessionID: "admin", Evidence: "auto"}
		env := Env{Now: time.Now, Architecture: func(_ context.Context, repo, target, commit string) error {
			if repo != in.Path || target != "main" || commit != in.Commit {
				t.Fatalf("wrong preflight identity: %s %s %s", repo, target, commit)
			}
			return errors.New("archlint: internal/executor exceeds its line cap")
		}}
		env.Head = func(context.Context, string, string) (string, error) { return strings.Repeat("b", 40), nil }
		env.Roadmap = func(string) (string, error) { return strings.Repeat("c", 64), nil }
		call := func(_ context.Context, tool string, _ map[string]any) (map[string]any, error) {
			if !found {
				switch tool {
				case "forge_ci":
					return map[string]any{"id": "plan-job"}, nil
				case "job_wait":
					return nil, nil
				case "job_output":
					body, _ := json.Marshal(map[string]string{"commit": in.Commit, "export_digest": strings.Repeat("c", 64)})
					return map[string]any{"text": string(body)}, nil
				}
			}
			if tool == "integration_enqueue" && !found {
				return map[string]any{}, nil
			}
			if tool != "integration_status" {
				t.Fatalf("called %s after preflight failure", tool)
			}
			return map[string]any{"found": found, "item": map[string]any{"request": map[string]any{"commit": in.Commit}}}, nil
		}
		out, err := Step(context.Background(), env, in, call)
		if err != nil || out.Stage != "ARCHLINT_FAILED" || !strings.Contains(out.Detail, "internal/executor") {
			t.Fatalf("preflight refusal = %+v, %v", out, err)
		}
	}
}

func TestShipAllowsStartedItemsToReconcile(t *testing.T) {
	in := IntegrationShipInput{Path: "/root/repos/mcpshka", Branch: "candidate", Commit: strings.Repeat("a", 40), AdminSessionID: "admin", Evidence: "module"}
	for _, state := range []string{"integrating", "integrated"} {
		stop := errors.New("existing permit")
		env := Env{Now: time.Now, Architecture: func(context.Context, string, string, string) error {
			t.Fatal("archlint preflight blocked reconciliation")
			return nil
		}}
		_, err := Step(context.Background(), env, in, func(_ context.Context, tool string, _ map[string]any) (map[string]any, error) {
			if tool == "integration_status" {
				return map[string]any{"found": true, "item": map[string]any{"state": state, "request": map[string]any{"commit": in.Commit}}}, nil
			}
			if tool != "integration_test_prepare" {
				t.Fatalf("unexpected tool %s", tool)
			}
			return nil, stop
		})
		if !errors.Is(err, stop) {
			t.Fatalf("%s: %v", state, err)
		}
	}
}

func TestShipReportsSealedArchlintFailure(t *testing.T) {
	in := IntegrationShipInput{Path: "/root/repos/mcpshka", Branch: "candidate", Commit: strings.Repeat("a", 40), AdminSessionID: "admin", Evidence: "module"}
	out, err := Step(context.Background(), Env{Now: time.Now}, in, func(_ context.Context, tool string, _ map[string]any) (map[string]any, error) {
		switch tool {
		case "integration_status":
			return map[string]any{"found": true, "item": map[string]any{"request": map[string]any{"commit": in.Commit}}}, nil
		case "integration_test_prepare":
			return map[string]any{"state": "SEALED"}, nil
		case "exec_start":
			return map[string]any{"id": "job"}, nil
		case "job_output":
			raw, _ := json.Marshal(map[string]any{"state": "FENCED", "result": map[string]any{"state": "FAILED", "output": distributedci.ArchlintFailed + "\n"}})
			return map[string]any{"text": string(raw)}, nil
		default:
			return nil, errors.New("unexpected tool " + tool)
		}
	})
	if err != nil || out.Stage != "TEST_FAILED" || !strings.Contains(out.Detail, "remaining tests were skipped") {
		t.Fatalf("sealed refusal = %+v, %v", out, err)
	}
}

func TestShipAutoUsesFencedDistributedEvidence(t *testing.T) {
	in := IntegrationShipInput{Path: "/root/repos/mcpshka", Branch: "candidate", Commit: strings.Repeat("a", 40), AdminSessionID: "admin", Evidence: "auto"}
	table := distributedci.ShardTableHeader + "0\tH96\tPASS\t" + strings.Repeat("b", 32) + "\t3.100\n"
	out, err := Step(context.Background(), Env{Now: time.Now}, in, func(_ context.Context, tool string, args map[string]any) (map[string]any, error) {
		switch tool {
		case "integration_status":
			return map[string]any{"found": true, "item": map[string]any{"request": map[string]any{"commit": in.Commit}}}, nil
		case "forge_ci":
			if args["provider"] != "distributed" || args["mode"] != "publish" {
				t.Fatal(args)
			}
			return map[string]any{"id": "forge"}, nil
		case "job_wait":
			return nil, nil
		case "integration_test_prepare":
			if args["evidence"] != "distributed" || args["admin_session_id"] != in.AdminSessionID {
				t.Fatal(args)
			}
			return map[string]any{"state": "SEALED", "permit_id": "permit"}, nil
		case "exec_start":
			return map[string]any{"id": "executor"}, nil
		case "job_output":
			if args["job_id"] == "forge" {
				return map[string]any{"text": `{"state":"MODULE_REQUIRED","table":"untrusted"}`}, nil
			}
			raw, _ := json.Marshal(map[string]any{"state": "FENCED", "result": map[string]any{"state": "SUCCEEDED", "output": "verified\n" + table}})
			return map[string]any{"text": string(raw)}, nil
		default:
			return nil, errors.New("unexpected tool " + tool)
		}
	})
	if err != nil || out.Stage != "READY_FOR_APPROVAL" || out.ShardTable != table {
		t.Fatalf("%+v, %v", out, err)
	}
}

func TestShipStopsExactPolicyRefusalBeforeAdmission(t *testing.T) {
	in := IntegrationShipInput{Path: "/root/repos/mcpshka", Branch: "candidate", Commit: strings.Repeat("a", 40), AdminSessionID: "admin", Evidence: "auto"}
	for _, tc := range []struct{ name, code, commit, stage string }{
		{"policy refusal", "DISTRIBUTED_EXPORT_POLICY_REFUSED", in.Commit, "CI_EXPORT_REJECTED"},
		{"generic hold", "DISTRIBUTED_PLAN_REFUSED", in.Commit, "CI_HOLD"},
		{"wrong commit", "DISTRIBUTED_EXPORT_POLICY_REFUSED", strings.Repeat("b", 40), "CI_HOLD"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := Env{Now: time.Now,
				Head:    func(context.Context, string, string) (string, error) { return strings.Repeat("d", 40), nil },
				Roadmap: func(string) (string, error) { return strings.Repeat("e", 64), nil },
			}
			out, err := Step(context.Background(), env, in, func(_ context.Context, tool string, args map[string]any) (map[string]any, error) {
				switch tool {
				case "integration_status":
					return map[string]any{"found": false}, nil
				case "forge_ci":
					if args["mode"] != "plan" || args["commit"] != in.Commit {
						t.Fatalf("expected read-only plan: %v", args)
					}
					return map[string]any{"id": "plan-job"}, nil
				case "job_wait":
					return nil, nil
				case "job_output":
					body, _ := json.Marshal(map[string]string{"state": "HOLD", "code": tc.code, "commit": tc.commit, "detail": "audit report"})
					return map[string]any{"text": string(body)}, nil
				default:
					t.Fatalf("unexpected effect: %s", tool)
					return nil, nil
				}
			})
			if err != nil || out.Stage != tc.stage || out.Commit != in.Commit {
				t.Fatalf("result %+v, error %v", out, err)
			}
		})
	}
}
