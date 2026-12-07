package projectlease

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"mcpshka/internal/authn"
	"mcpshka/internal/failure"
	"mcpshka/internal/gitops"
	"mcpshka/internal/jobs"
)

// Worktree requires Git metadata in the allowed roots, including the shared
// metadata of a linked worktree. The older lease API also accepts plain folders.
func (s *Service) Worktree(path string) (string, error) {
	root, err := s.git.RepoRoot(path)
	if err == nil {
		common, commonErr := gitops.CommonDir(root)
		if commonErr == nil && filepath.Base(common) == ".git" {
			head := filepath.Join(common, "HEAD")
			if real, err := s.policy.ResolveExisting(head); err == nil && real == head {
				if info, err := os.Lstat(real); err == nil && info.Mode().IsRegular() {
					return root, nil
				}
			}
		}
	}
	return "", failure.Rejected("PROJECT_SCOPE_REQUIRED", "projectlease.Worktree", "writes outside a project require the host broker and Face ID", err)
}

// HeldByPrincipal returns the lease this caller already holds on path, e.g.
// the one fs_write took implicitly. Audit 07.12: the same agent's explicit
// project_lease_acquire got LEASE_BUSY naming itself as the holder (A-7).
func (s *Service) HeldByPrincipal(path, principal string) (AcquireResult, bool) {
	if principal == "" {
		return AcquireResult{}, false
	}
	root, err := s.projectRoot(path)
	if err != nil {
		return AcquireResult{}, false
	}
	current, err := s.readRecord(s.leasePath(root))
	if err != nil || current.Principal != principal || current.Token == "" || !recoverableInteractive(current, root) {
		return AcquireResult{}, false
	}
	return AcquireResult{Status: publicStatus(current), Token: current.Token, AlreadyHeld: true}, true
}

// HeldByCaller is HeldByPrincipal for the authenticated MCP caller of ctx.
func (s *Service) HeldByCaller(ctx context.Context, path string) (AcquireResult, bool) {
	principal, err := authn.ProjectPrincipal(ctx)
	if err != nil {
		return AcquireResult{}, false
	}
	return s.HeldByPrincipal(path, principal)
}

func (s *Service) principalToken(root, principal string) (string, error) {
	if s.database == nil || s.stateErr != nil {
		return "", errors.New("tracked interactive holder and SQLite authority required: HOLD")
	}
	current, err := s.readRecord(s.leasePath(root))
	if errors.Is(err, os.ErrNotExist) {
		execution, err := randomToken()
		if err != nil {
			return "", err
		}
		held, err := s.acquire(root, "mcp:"+authn.HashToken(principal)[:12], execution[:32], "", principal, nil)
		return held.Token, err
	}
	if err != nil {
		return "", err
	}
	if current.Principal != principal || !recoverableInteractive(current, root) {
		return "", principalResumeRefusal(root)
	}
	if time.Since(current.HeartbeatAt) >= jobs.HolderKeepaliveInterval {
		if _, err := s.HeartbeatRefresh(root, current.Token); err != nil {
			return "", err
		}
	}
	return current.Token, nil
}

func (s *Service) ProjectWrite(m *jobs.Manager, workflowGuard func(string, string) error) func(context.Context, []string, string, func(string) error) error {
	return func(ctx context.Context, paths []string, token string, write func(string) error) error {
		principal, err := authn.ProjectPrincipal(ctx)
		if err != nil {
			return failure.BeforeDispatch(err)
		}
		root := ""
		for i, path := range paths {
			anchor, err := s.policy.CheckWorkdir(path)
			if err != nil {
				return failure.BeforeDispatch(err)
			}
			if principal != "" {
				anchor, err = s.Worktree(anchor)
				if err != nil {
					return err
				}
				if root != "" && root != anchor {
					return failure.BeforeDispatch(errors.New("write must stay within one project worktree"))
				}
				root = anchor
			}
			paths[i] = anchor
		}
		started := false
		err = m.WithIdleProjects(paths, func() error {
			for _, path := range paths {
				if err := workflowGuard(path, ""); err != nil {
					return failure.BeforeDispatch(err)
				}
				if principal == "" && token == "" {
					if err := s.Guard(path, ""); err != nil {
						return failure.BeforeDispatch(err)
					}
				}
			}
			if principal != "" && token == "" {
				var err error
				token, err = s.principalToken(root, principal)
				if err != nil {
					return failure.BeforeDispatch(err)
				}
			}
			effect := func() error {
				started = true
				return write(token)
			}
			if token == "" {
				return effect()
			}
			return s.WithInteractiveHolders(paths, token, effect)
		})
		if err != nil && !started {
			return failure.BeforeDispatch(err)
		}
		return err
	}
}

func (s *Service) JobHolder(workflowGuard func(string, string) error) func(string, string, string, bool, func(string) error) (string, error) {
	return func(path, principal, token string, readOnly bool, idle func(string) error) (string, error) {
		root, err := s.Worktree(path)
		if err != nil {
			if readOnly && token == "" {
				return "", nil
			}
			return "", err
		}
		if token != "" {
			return token, nil
		}
		if err := workflowGuard(root, ""); err != nil {
			return "", err
		}
		if err := idle(root); err != nil {
			return "", err
		}
		return s.principalToken(root, principal)
	}
}
