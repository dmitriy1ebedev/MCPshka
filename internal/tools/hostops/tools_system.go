package hostops

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/controlplane"
	"mcpshka/internal/policy"
	"mcpshka/internal/protectedcore"
	"mcpshka/internal/systeminfo"
	"mcpshka/internal/tooldef"
)

func RegisterSystem(add func(tooldef.Def), d Deps) {
	controlService := d.Control
	closed := false
	var capabilities hostCapabilities
	var expires time.Time
	var capabilitiesMu sync.Mutex

	add(tooldef.New(&mcp.Tool{
		Name:        "host_capabilities",
		Description: "Inspect this host: OS, architecture, PID 1, Go/Python/Git/Docker versions, RAM, disk, and the default command policy. Cached for five minutes. Project profiles, broker and Face ID gates apply at execution.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in EmptyInput) (*mcp.CallToolResult, hostCapabilities, error) {
		capabilitiesMu.Lock()
		defer capabilitiesMu.Unlock()
		if time.Now().After(expires) {
			var err error
			capabilities, err = readHostCapabilities(ctx, d.Manager.Policy())
			if err != nil {
				return nil, capabilities, err
			}
			expires = time.Now().Add(5 * time.Minute)
		}
		return nil, capabilities, nil
	}))

	add(tooldef.New(&mcp.Tool{
		Name:        "protected_core_list",
		Description: "Return the machine-readable protected-core manifest: auth, policy, approvals, updater, rescue and the manifest itself. Listing does not activate or mutate protected core.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in EmptyInput) (*mcp.CallToolResult, ProtectedCoreResult, error) {
		return nil, ProtectedCoreResult{Components: protectedcore.Components()}, nil
	}))

	add(tooldef.New(&mcp.Tool{
		Name:        "device_status",
		Description: "Return a compact snapshot of the local Linux device: host, uptime, load, memory, disk and CPU temperature.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in EmptyInput) (*mcp.CallToolResult, systeminfo.Info, error) {
		info, err := systeminfo.Read()
		return nil, info, err
	}))

	add(tooldef.New(&mcp.Tool{
		Name:        "control_path_status",
		Description: "Return bounded control-plane survivability state: active primary MCP path, transport-only fallbacks, verified backups, LANE authority, rollback readiness and emergency state.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in EmptyInput) (*mcp.CallToolResult, controlplane.Snapshot, error) {
		out, err := controlService.Snapshot(ctx)
		return nil, out, err
	}))

	add(tooldef.New(&mcp.Tool{
		Name:        "mutation_preflight",
		Description: "Assess control-plane blast radius before risky mutations. It blocks direct network writes on LANE-managed nodes, protects the only verified management path, requires verified cutover paths and enforces staged/timed rollback requirements.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in MutationPreflightInput) (*mcp.CallToolResult, controlplane.Preflight, error) {
		out, err := controlService.Preflight(ctx, controlplane.MutationRequest{
			Kind: in.Kind, ViaProvider: in.ViaProvider, AffectedPaths: in.AffectedPaths,
			Staged: in.Staged, RollbackSeconds: in.RollbackSeconds,
			NewPath: in.NewPath, DisableOldPath: in.DisableOldPath, Effective: in.Effective,
		})
		return nil, out, err
	}))
}

type hostCapabilities struct {
	OS              string                `json:"os"`
	Arch            string                `json:"arch"`
	Init            string                `json:"init"`
	Versions        map[string]string     `json:"versions"`
	MemoryTotalKB   uint64                `json:"memory_total_kb"`
	MemoryAvailKB   uint64                `json:"memory_available_kb"`
	DiskTotalBytes  uint64                `json:"disk_total_bytes"`
	DiskFreeBytes   uint64                `json:"disk_free_bytes"`
	DefaultProfile  string                `json:"default_profile"`
	AllowedClasses  []policy.CommandClass `json:"allowed_command_classes"`
	AllowedWorkdirs []string              `json:"allowed_workdirs"`
	DeniedCommands  []string              `json:"denied_commands"`
}

func readHostCapabilities(ctx context.Context, p *policy.Policy) (hostCapabilities, error) {
	info, err := systeminfo.Read()
	if err != nil {
		return hostCapabilities{}, err
	}
	pid1, _ := os.ReadFile("/proc/1/comm")
	init := strings.TrimSpace(string(pid1))
	if init == "" {
		init = "unavailable"
	}
	out := hostCapabilities{
		OS: info.OS, Arch: info.Arch, Init: init, Versions: map[string]string{},
		MemoryTotalKB: info.MemoryTotalKB, MemoryAvailKB: info.MemoryAvailKB,
		DiskTotalBytes: info.DiskTotalBytes, DiskFreeBytes: info.DiskFreeBytes,
		DefaultProfile: p.DefaultProfile, AllowedClasses: []policy.CommandClass{},
		AllowedWorkdirs: []string{}, DeniedCommands: []string{},
	}
	for _, probe := range []struct{ key, executable, arg string }{
		{"go", "go", "version"}, {"python", "python3", "--version"},
		{"git", "git", "--version"}, {"docker", "docker", "--version"},
	} {
		probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		version, err := exec.CommandContext(probeCtx, probe.executable, probe.arg).CombinedOutput()
		cancel()
		out.Versions[probe.key] = "unavailable"
		if text := strings.TrimSpace(string(version)); err == nil && text != "" {
			out.Versions[probe.key] = text
		}
	}
	role, known := p.Profiles[p.DefaultProfile]
	for _, class := range []policy.CommandClass{policy.ClassReadOnly, policy.ClassMutating, policy.ClassDestructive, policy.ClassPrivileged} {
		if (len(p.AllowedCommandClasses) == 0 || p.AllowedCommandClasses[class]) &&
			(len(p.Profiles) == 0 || known && (len(role.AllowedCommandClasses) == 0 || role.AllowedCommandClasses[class])) {
			out.AllowedClasses = append(out.AllowedClasses, class)
		}
	}
	for _, root := range p.AllowedWorkdirs {
		if p.CheckHostTmp(root) == nil {
			out.AllowedWorkdirs = append(out.AllowedWorkdirs, root)
		}
	}
	for name := range p.DeniedCommands {
		out.DeniedCommands = append(out.DeniedCommands, name)
	}
	slices.Sort(out.DeniedCommands)
	return out, ctx.Err()
}
