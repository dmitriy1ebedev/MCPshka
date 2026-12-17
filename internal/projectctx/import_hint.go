package projectctx

import (
	"fmt"
	"path/filepath"
	"strings"
)

// importHint turns NOT_FOUND into the next step (R5: the owner went to RDC
// when project_context could not see a project): a directory outside the
// roots is imported with project_repo_preview → project_repo_adopt.
func importHint(path string, err error) error {
	msg := err.Error()
	if !strings.Contains(msg, "outside allowed roots") && !strings.Contains(msg, "no such file") {
		return err
	}
	name := filepath.Base(filepath.Clean(path))
	return fmt.Errorf("%w; NOT_FOUND: to work on it import it: project_repo_preview path=/root/repos/%s source=%s (a /root/<name> directory is moved in; omit for an empty repo) → project_repo_adopt (Face ID); a project that lives only on GitHub/GitVerse/MosHub: adopt the empty directory, then git_provider_clone provider=… owner=… repo=%s path=/root/repos/%s (MCP-305)", err, name, path, name, name)
}
