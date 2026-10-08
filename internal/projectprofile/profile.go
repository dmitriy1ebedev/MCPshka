package projectprofile

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"mcpshka/internal/policy"
	"mcpshka/internal/project"
)

const (
	SchemaV1                  = "mcpshka.project-profile/v1"
	localProfilePath          = ".mcpshka/profile.json"
	maxProfileBytes     int64 = 64 * 1024
	maxWorkflows              = 16
	maxArgs                   = 64
	maxArgBytes               = 4096
	maxNameBytes              = 64
	maxDescriptionBytes       = 512
	maxTimeoutSeconds         = 21600
	maxOutputBytes      int64 = 64 * 1024 * 1024
)

type Match struct {
	Module  string   `json:"module,omitempty"`
	Markers []string `json:"markers,omitempty"`
}

type Workflow struct {
	Command          string   `json:"command"`
	Args             []string `json:"args,omitempty"`
	TimeoutSeconds   int64    `json:"timeout_seconds,omitempty"`
	OutputLimitBytes int64    `json:"output_limit_bytes,omitempty"`
}

type Profile struct {
	Schema      string              `json:"schema"`
	Name        string              `json:"name"`
	Description string              `json:"description,omitempty"`
	Match       Match               `json:"match,omitempty"`
	Workflows   map[string]Workflow `json:"workflows"`
}

type Resolution struct {
	Root    string  `json:"root"`
	Source  string  `json:"source"`
	Profile Profile `json:"profile"`
}

type Plan struct {
	Fingerprint      string   `json:"fingerprint"`
	Root             string   `json:"root"`
	Profile          string   `json:"profile"`
	Source           string   `json:"source"`
	Workflow         string   `json:"workflow"`
	Command          string   `json:"command"`
	Args             []string `json:"args,omitempty"`
	TimeoutSeconds   int64    `json:"timeout_seconds"`
	OutputLimitBytes int64    `json:"output_limit_bytes"`
}

type Service struct {
	policy   *policy.Policy
	projects *project.Service
	builtins []Profile
}

func New(p *policy.Policy) *Service {
	if p == nil {
		p = policy.Default()
	}
	return &Service{
		policy:   p,
		projects: project.New(p),
		builtins: []Profile{diagProfile()},
	}
}

func (s *Service) Resolve(path string) (Resolution, error) {
	detected, err := s.projects.Detect(path)
	if err != nil {
		return Resolution{}, err
	}
	root := detected.Root

	local := filepath.Join(root, localProfilePath)
	if info, err := os.Lstat(local); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return Resolution{}, fmt.Errorf("%s must be a regular non-symlink file", localProfilePath)
		}
		profile, err := readProfile(local)
		if err != nil {
			return Resolution{}, err
		}
		if err := validateMatch(profile.Match, detected); err != nil {
			return Resolution{}, fmt.Errorf("repository profile does not match project: %w", err)
		}
		return Resolution{Root: root, Source: "repository", Profile: profile}, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return Resolution{}, err
	}

	for _, profile := range s.builtins {
		if validateMatch(profile.Match, detected) == nil {
			return Resolution{Root: root, Source: "builtin", Profile: cloneProfile(profile)}, nil
		}
	}
	return Resolution{}, fmt.Errorf("no reusable project profile matched %s", root)
}

func (s *Service) Plan(path, workflow string) (Plan, error) {
	workflow = strings.TrimSpace(workflow)
	if !validToken(workflow) {
		return Plan{}, fmt.Errorf("invalid workflow name %q", workflow)
	}
	resolved, err := s.Resolve(path)
	if err != nil {
		return Plan{}, err
	}
	item, ok := resolved.Profile.Workflows[workflow]
	if !ok {
		names := make([]string, 0, len(resolved.Profile.Workflows))
		for name := range resolved.Profile.Workflows {
			names = append(names, name)
		}
		sort.Strings(names)
		return Plan{}, fmt.Errorf("workflow %q is not defined by profile %q; available=%s", workflow, resolved.Profile.Name, strings.Join(names, ","))
	}
	plan := Plan{
		Root:             resolved.Root,
		Profile:          resolved.Profile.Name,
		Source:           resolved.Source,
		Workflow:         workflow,
		Command:          item.Command,
		Args:             append([]string(nil), item.Args...),
		TimeoutSeconds:   item.TimeoutSeconds,
		OutputLimitBytes: item.OutputLimitBytes,
	}
	// Bind an AI handoff to the exact resolved execution plan. The hash
	// excludes itself and changes whenever command, arguments or limits change.
	encoded, err := json.Marshal(plan)
	if err != nil {
		return Plan{}, fmt.Errorf("encode workflow plan: %w", err)
	}
	digest := sha256.Sum256(encoded)
	plan.Fingerprint = hex.EncodeToString(digest[:])
	return plan, nil
}

func readProfile(path string) (Profile, error) {
	f, err := os.Open(path)
	if err != nil {
		return Profile{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxProfileBytes+1))
	if err != nil {
		return Profile{}, err
	}
	if int64(len(data)) > maxProfileBytes {
		return Profile{}, fmt.Errorf("profile exceeds %d-byte limit", maxProfileBytes)
	}
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	var profile Profile
	if err := dec.Decode(&profile); err != nil {
		return Profile{}, fmt.Errorf("decode project profile: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return Profile{}, errors.New("project profile contains trailing JSON values")
		}
		return Profile{}, fmt.Errorf("decode trailing project profile data: %w", err)
	}
	if err := validateProfile(profile); err != nil {
		return Profile{}, err
	}
	return profile, nil
}

func validateProfile(profile Profile) error {
	if profile.Schema != SchemaV1 {
		return fmt.Errorf("unsupported profile schema %q", profile.Schema)
	}
	if !validToken(profile.Name) {
		return fmt.Errorf("invalid profile name %q", profile.Name)
	}
	if len(profile.Description) > maxDescriptionBytes || strings.ContainsAny(profile.Description, "\x00\r\n") {
		return errors.New("invalid profile description")
	}
	if len(profile.Workflows) == 0 || len(profile.Workflows) > maxWorkflows {
		return fmt.Errorf("workflows must contain 1..%d entries", maxWorkflows)
	}
	for name, workflow := range profile.Workflows {
		if !validToken(name) {
			return fmt.Errorf("invalid workflow name %q", name)
		}
		if err := validateWorkflow(name, workflow); err != nil {
			return err
		}
	}
	for _, marker := range profile.Match.Markers {
		if marker == "" || marker != filepath.Base(marker) || marker == "." || marker == ".." {
			return fmt.Errorf("invalid profile marker %q", marker)
		}
	}
	if strings.ContainsAny(profile.Match.Module, "\x00\r\n") {
		return errors.New("invalid module matcher")
	}
	return nil
}

func validateWorkflow(name string, workflow Workflow) error {
	if workflow.Command == "" || workflow.Command != filepath.Base(workflow.Command) || !validCommand(workflow.Command) {
		return fmt.Errorf("workflow %q has invalid command %q", name, workflow.Command)
	}
	if len(workflow.Args) > maxArgs {
		return fmt.Errorf("workflow %q has too many arguments", name)
	}
	for _, arg := range workflow.Args {
		if len(arg) > maxArgBytes || strings.ContainsAny(arg, "\x00\r\n") {
			return fmt.Errorf("workflow %q has invalid argument", name)
		}
	}
	if workflow.TimeoutSeconds <= 0 || workflow.TimeoutSeconds > maxTimeoutSeconds {
		return fmt.Errorf("workflow %q timeout_seconds must be 1..%d", name, maxTimeoutSeconds)
	}
	if workflow.OutputLimitBytes <= 0 || workflow.OutputLimitBytes > maxOutputBytes {
		return fmt.Errorf("workflow %q output_limit_bytes must be 1..%d", name, maxOutputBytes)
	}
	return nil
}

func validateMatch(match Match, detected project.Result) error {
	if match.Module == "" && len(match.Markers) == 0 {
		return errors.New("profile match must declare module or markers")
	}
	if match.Module != "" && detected.Description != match.Module {
		return fmt.Errorf("module=%q want=%q", detected.Description, match.Module)
	}
	have := make(map[string]bool, len(detected.Markers))
	for _, marker := range detected.Markers {
		have[marker] = true
	}
	for _, marker := range match.Markers {
		if !have[marker] {
			return fmt.Errorf("missing marker %q", marker)
		}
	}
	return nil
}

func validToken(value string) bool {
	if value == "" || len(value) > maxNameBytes {
		return false
	}
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			continue
		}
		return false
	}
	return true
}

func validCommand(value string) bool {
	if value == "" || len(value) > maxNameBytes {
		return false
	}
	for _, r := range value {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') ||
			r == '-' || r == '_' || r == '.' || r == '+' {
			continue
		}
		return false
	}
	return true
}

func cloneProfile(in Profile) Profile {
	out := in
	out.Match.Markers = append([]string(nil), in.Match.Markers...)
	out.Workflows = make(map[string]Workflow, len(in.Workflows))
	for name, workflow := range in.Workflows {
		workflow.Args = append([]string(nil), workflow.Args...)
		out.Workflows[name] = workflow
	}
	return out
}

func diagProfile() Profile {
	return Profile{
		Schema:      SchemaV1,
		Name:        "diag",
		Description: "DIAG Go/Make development workflows with bounded execution defaults.",
		Match: Match{
			Module:  "gitverse.ru/dmitriy_1ebedev/diag",
			Markers: []string{"go.mod", "Makefile"},
		},
		Workflows: map[string]Workflow{
			"test": {
				Command: "make", Args: []string{"test"},
				TimeoutSeconds: 1800, OutputLimitBytes: 32 * 1024 * 1024,
			},
			"build": {
				Command: "make", Args: []string{"build"},
				TimeoutSeconds: 1200, OutputLimitBytes: 16 * 1024 * 1024,
			},
			"check": {
				Command: "make", Args: []string{"vet"},
				TimeoutSeconds: 600, OutputLimitBytes: 8 * 1024 * 1024,
			},
		},
	}
}
