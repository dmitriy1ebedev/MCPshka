package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/metrics"
	"strings"
	"time"

	"github.com/dop251/goja"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// code_run is Code Mode (Cloudflare, ROADMAP S5.CM): the model writes one
// short JavaScript that chains MCPshka calls and keeps the intermediate
// results out of its context. Stage 1 is read-only: mcp.call reaches only
// tools annotated ReadOnlyHint, through r.invoke — the same wrapper as
// tool_invoke (scope, audit, receipts, tool_usage spans with route=code).
// The engine is goja (pure Go, no Node, no cloud). goja has no heap cap, so
// the run is bounded from outside: one run at a time, a heap watchdog, time,
// call and output limits, and no ArrayBuffer/typed arrays (the 2026 goja
// ArrayBuffer RCE class and the cheapest way to allocate big).

type CodeRunInput struct {
	Script         string `json:"script" jsonschema:"JavaScript body; return the result. mcp.call(name, args) returns the tool's output object or throws; console.log(...) is kept. Example: const s = mcp.call('git_status', {path: '/root/repos/lane'}); return s.branch"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty" jsonschema:"1..60, default 20"`
	MaxCalls       int    `json:"max_calls,omitempty" jsonschema:"1..50 tool calls, default 20"`
}

type CodeRunCall struct {
	Tool  string `json:"tool"`
	MS    int64  `json:"ms"`
	Error string `json:"error,omitempty"`
}

type CodeRunResult struct {
	Result any           `json:"result,omitempty"`
	Logs   []string      `json:"logs,omitempty"`
	Calls  []CodeRunCall `json:"calls"`
	Error  string        `json:"error,omitempty"`
}

const (
	codeMaxScript   = 32 << 10
	codeMaxOutput   = 64 << 10
	codeMaxLogs     = 64
	codeHeapGrowth  = 128 << 20
	codeStackFrames = 256
)

var codeSlot = make(chan struct{}, 1)

var codeRemoved = []string{"ArrayBuffer", "SharedArrayBuffer", "DataView", "Int8Array", "Uint8Array", "Uint8ClampedArray", "Int16Array", "Uint16Array", "Int32Array", "Uint32Array", "Float32Array", "Float64Array", "BigInt64Array", "BigUint64Array", "Atomics", "WebAssembly"}

func registerCodeRun(r *toolRegistry) {
	closed := false
	tool := &mcp.Tool{
		Name:        "code_run",
		Description: "Code Mode: run one short JavaScript that chains READ-ONLY MCPshka tools (mcp.call(name, args) → output object; throws on error) and returns only the final value — many calls, one round trip, intermediate results stay out of the chat. Mutating tools are refused (POLICY_DENIED): call those directly. Limits: 60 s, 50 calls, 64 KiB result, no network/fs/shell. Schemas: tool_resolve.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}
	captureCapability[CodeRunInput, CodeRunResult](r, tool)
	mcp.AddTool(r.server, tool, func(ctx context.Context, req *mcp.CallToolRequest, in CodeRunInput) (*mcp.CallToolResult, CodeRunResult, error) {
		out, err := r.codeRun(invocationContext(ctx, req), in)
		return &mcp.CallToolResult{IsError: out.Error != ""}, out, err
	})
}

func (r *toolRegistry) readOnlyTool(name string) bool {
	r.catalogMu.RLock()
	defer r.catalogMu.RUnlock()
	t := r.catalog[name]
	return t != nil && t.Annotations != nil && t.Annotations.ReadOnlyHint
}

func (r *toolRegistry) codeRun(ctx context.Context, in CodeRunInput) (CodeRunResult, error) {
	out := CodeRunResult{Calls: []CodeRunCall{}}
	if strings.TrimSpace(in.Script) == "" || len(in.Script) > codeMaxScript {
		return out, fmt.Errorf("script must be 1..%d bytes", codeMaxScript)
	}
	timeout := time.Duration(clampInt(in.TimeoutSeconds, 1, 60, 20)) * time.Second
	maxCalls := clampInt(in.MaxCalls, 1, 50, 20)
	select {
	case codeSlot <- struct{}{}:
		defer func() { <-codeSlot }()
	default:
		return out, errors.New("BUSY: another code_run is running; retry in a few seconds")
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	vm := goja.New()
	vm.SetMaxCallStackSize(codeStackFrames)
	for _, name := range codeRemoved {
		_ = vm.GlobalObject().Delete(name)
	}
	console := vm.NewObject()
	_ = console.Set("log", func(call goja.FunctionCall) goja.Value {
		if len(out.Logs) < codeMaxLogs {
			parts := make([]string, 0, len(call.Arguments))
			for _, a := range call.Arguments {
				parts = append(parts, a.String())
			}
			line := strings.Join(parts, " ")
			out.Logs = append(out.Logs, line[:min(len(line), 1024)])
		}
		return goja.Undefined()
	})
	_ = vm.Set("console", console)
	api := vm.NewObject()
	_ = api.Set("call", func(name string, args map[string]any) goja.Value {
		if len(out.Calls) >= maxCalls {
			panic(vm.NewGoError(fmt.Errorf("LIMIT: more than %d calls", maxCalls)))
		}
		if name == "code_run" || name == "tool_invoke" || !r.readOnlyTool(name) {
			out.Calls = append(out.Calls, CodeRunCall{Tool: name, Error: "POLICY_DENIED"})
			panic(vm.NewGoError(fmt.Errorf("POLICY_DENIED: %s is not a read-only tool; call it directly", name)))
		}
		start := time.Now()
		res, err := r.invoke(withRoute(ctx, "code"), ToolInvokeInput{Name: name, Arguments: args})
		c := CodeRunCall{Tool: name, MS: time.Since(start).Milliseconds()}
		if err == nil && res.IsError {
			err = errors.New(strings.Join(res.Content, " "))
		}
		if err != nil {
			c.Error = err.Error()[:min(len(err.Error()), 300)]
			out.Calls = append(out.Calls, c)
			panic(vm.NewGoError(fmt.Errorf("%s: %s", name, c.Error)))
		}
		out.Calls = append(out.Calls, c)
		var v any
		raw, _ := json.Marshal(res.Output)
		_ = json.Unmarshal(raw, &v)
		return vm.ToValue(v)
	})
	_ = vm.Set("mcp", api)

	stop := watchHeap(ctx, vm)
	defer stop()
	go func() {
		<-ctx.Done()
		vm.Interrupt("TIMEOUT: " + timeout.String())
	}()

	v, err := vm.RunString("(function(){\n" + in.Script + "\n})()")
	if err != nil {
		var intr *goja.InterruptedError
		if errors.As(err, &intr) {
			out.Error = fmt.Sprint(intr.Value())
		} else {
			out.Error = err.Error()
		}
		out.Error = out.Error[:min(len(out.Error), 2048)]
		return out, nil
	}
	if v != nil && !goja.IsUndefined(v) && !goja.IsNull(v) {
		raw, err := json.Marshal(v.Export())
		if err != nil {
			out.Error = "result is not JSON: " + err.Error()
			return out, nil
		}
		if len(raw) > codeMaxOutput {
			out.Error = fmt.Sprintf("LIMIT: result %d bytes > %d; return less", len(raw), codeMaxOutput)
			return out, nil
		}
		_ = json.Unmarshal(raw, &out.Result)
	}
	return out, nil
}

// watchHeap interrupts the script when the process heap grows by more than
// codeHeapGrowth during the run (runtime/metrics: no stop-the-world).
func watchHeap(ctx context.Context, vm *goja.Runtime) func() {
	sample := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	read := func() uint64 {
		metrics.Read(sample)
		if sample[0].Value.Kind() == metrics.KindUint64 {
			return sample[0].Value.Uint64()
		}
		return 0
	}
	base := read()
	done := make(chan struct{})
	go func() {
		t := time.NewTicker(50 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-t.C:
				if base > 0 && read() > base+codeHeapGrowth {
					vm.Interrupt("LIMIT: script memory over 128 MiB")
					return
				}
			}
		}
	}()
	return func() { close(done) }
}

func clampInt(v, lo, hi, def int) int {
	if v == 0 {
		return def
	}
	return max(lo, min(hi, v))
}
