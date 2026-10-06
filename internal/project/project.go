package project

import (
	"os"
	"path/filepath"
	"strings"

	"remoutka/internal/gitops"
	"remoutka/internal/policy"
)

type Service struct {
	policy *policy.Policy
	git    *gitops.Service
}

func New(p *policy.Policy) *Service {
	if p == nil {
		p = policy.Default()
	}
	return &Service{policy: p, git: gitops.New(p)}
}

type Result struct {
	Path        string   "json:\"path\""
	Root        string   "json:\"root,omitempty\""
	Name        string   "json:\"name\""
	Kinds       []string "json:\"kinds\""
	Git         bool     "json:\"git\""
	Branch      string   "json:\"branch,omitempty\""
	Dirty       bool     "json:\"dirty,omitempty\""
	Markers     []string "json:\"markers,omitempty\""
	Description string   "json:\"description,omitempty\""
}

func (s *Service) Detect(path string) (Result, error) {
	real, err := s.policy.ResolveExisting(path)
	if err != nil {
		return Result{}, err
	}
	info, err := os.Stat(real)
	if err != nil {
		return Result{}, err
	}
	base := real
	if !info.IsDir() {
		base = filepath.Dir(real)
	}

	result := Result{Path: real, Root: base, Name: filepath.Base(base)}
	if root, err := s.git.RepoRoot(base); err == nil {
		result.Git = true
		result.Root = root
		result.Name = filepath.Base(root)
		if status, err := s.git.Status(root, 16*1024); err == nil {
			result.Branch = status.Branch
			result.Dirty = status.Dirty
		}
	}

	markers := []struct {
		name string
		kind string
	}{
		{"go.mod", "go"},
		{"package.json", "node"},
		{"pyproject.toml", "python"},
		{"requirements.txt", "python"},
		{"Cargo.toml", "rust"},
		{"Dockerfile", "docker"},
		{"docker-compose.yml", "docker-compose"},
		{"compose.yml", "docker-compose"},
	}
	seen := map[string]bool{}
	for _, marker := range markers {
		if _, err := os.Stat(filepath.Join(result.Root, marker.name)); err == nil {
			result.Markers = append(result.Markers, marker.name)
			if !seen[marker.kind] {
				seen[marker.kind] = true
				result.Kinds = append(result.Kinds, marker.kind)
			}
		}
	}
	if b, err := os.ReadFile(filepath.Join(result.Root, "go.mod")); err == nil {
		line := strings.SplitN(string(b), "\n", 2)[0]
		if strings.HasPrefix(line, "module ") {
			result.Description = strings.TrimPrefix(line, "module ")
		}
	}
	return result, nil
}
