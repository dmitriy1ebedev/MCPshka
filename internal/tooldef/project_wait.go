package tooldef

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/sync/singleflight"
	"mcpshka/internal/authn"
	"mcpshka/internal/failure"
	"mcpshka/internal/gitops"
	"mcpshka/internal/idempotency"
	"mcpshka/internal/jobs"
	"mcpshka/internal/toolcontract"
)

// CoreInput checks paths before probing and derives stable project retry keys.
func (d Def) CoreInput(ctx context.Context, input map[string]any, in any, git *gitops.Service, manager *jobs.Manager) (any, error) {
	switch d.Tool.Name {
	case "exec_start":
		if exec, ok := in.(toolcontract.ExecStartInput); ok && manager != nil {
			for _, path := range append([]string{exec.Command, exec.Workdir}, exec.Args...) {
				if strings.HasPrefix(path, "-") {
					_, path, _ = strings.Cut(path, "=")
				}
				if err := manager.Policy().CheckHostTmp(path); err != nil {
					return nil, err
				}
			}
		}
	case "fs_write":
		if manager != nil {
			path, _ := input["path"].(string)
			if err := manager.Policy().CheckHostTmp(path); err != nil {
				return nil, err
			}
		}
		fallthrough
	case "fs_patch", "fs_move", "fs_mkdir", "project_test", "project_commit":
		if key, _ := input["idempotency_key"].(string); key == "" {
			delete(input, "idempotency_key")
			domain := authn.ClientOwner(ctx) + "\x00" + d.Tool.Name
			if d.Tool.Name == "project_test" || d.Tool.Name == "project_commit" {
				path, _ := input["path"].(string)
				var paths []string
				if d.Tool.Name == "project_commit" {
					for _, field := range []string{"files", "delete"} {
						items, _ := input[field].([]any)
						for _, item := range items {
							if name, ok := item.(string); ok {
								paths = append(paths, name)
							}
						}
					}
				}
				state, err := git.RetryState(path, paths)
				if err != nil {
					return nil, fmt.Errorf("project retry state: %w (supply an explicit idempotency_key to retry)", err)
				}
				domain += "\x00" + state
			}
			key, err := idempotency.Fingerprint(domain, input)
			if err != nil {
				return nil, err
			}
			input["idempotency_key"] = key
			return d.Decode(input)
		}
	}
	return in, nil
}

type mutation func(context.Context) (*mcp.CallToolResult, any, error)

func (d Def) ProjectWaiter(m *jobs.Manager) func(context.Context, map[string]any, mutation) (*mcp.CallToolResult, any, error) {
	return d.projectWaiter(m, jobs.MaxInlineWait)
}

func (d Def) projectWaiter(m *jobs.Manager, budget time.Duration) func(context.Context, map[string]any, mutation) (*mcp.CallToolResult, any, error) {
	name := d.Tool.Name
	var inflight singleflight.Group
	return func(ctx context.Context, input map[string]any, run mutation) (*mcp.CallToolResult, any, error) {
		if name != "project_test" && name != "project_commit" {
			return run(ctx)
		}
		if err := ctx.Err(); err != nil {
			return nil, d.Zero, err
		}
		key, err := idempotency.Fingerprint(authn.ClientOwner(ctx)+"\x00"+name, input)
		if err != nil {
			return nil, d.Zero, err
		}
		deadline := time.Now().Add(budget)
		timer := time.NewTimer(budget)
		defer timer.Stop()
		// Keep the durable mutation alive after the response. The group lets a retry
		// join dispatch while the receipt is still pending.
		reply := inflight.DoChan(key, func() (value any, err error) {
			defer func() {
				if recover() != nil {
					err = fmt.Errorf("%s interrupted during dispatch", name)
				}
			}()
			result, out, err := run(context.WithoutCancel(ctx))
			return projectReply{result, out}, err
		})
		next := &failure.Action{Tool: name, Arguments: map[string]any{"idempotency_key": input["idempotency_key"]}}
		select {
		case <-ctx.Done():
			return nil, d.Zero, ctx.Err()
		case <-timer.C:
			if name == "project_test" {
				return nil, toolcontract.ProjectTestResult{Next: next}, nil
			}
			return nil, toolcontract.ProjectCommitResult{Next: next}, nil
		case received := <-reply:
			if received.Err != nil {
				return nil, d.Zero, received.Err
			}
			r := received.Val.(projectReply)
			if out, ok := r.out.(toolcontract.ProjectTestResult); ok && out.Job.ID != "" && (r.result == nil || !r.result.IsError) {
				out.Job, err = m.WaitFor(ctx, out.Job.ID, time.Until(deadline))
				if err != nil {
					return nil, d.Zero, err
				}
				if out.Job.Active() {
					out.Next = next
				} else {
					if n := m.SkippedInJob(out.Job); n > 0 {
						out.Skipped = n
					}
					out.TestVerdict, out.Failures = m.Verdict(out.Job)
					out.Job = out.Job.Slim()
				}
				r.out = out
			}
			if r.result != nil {
				result := *r.result
				result.Content = append([]mcp.Content(nil), result.Content...)
				r.result = &result
			}
			return r.result, r.out, nil
		}
	}
}

type projectReply struct {
	result *mcp.CallToolResult
	out    any
}
