package memory

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
)

type optimizeTx struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
}

const endResult = "end-of-memory-statement\n"

// Keep the control reads and updates on one SQLite connection. Closing
// SQLite with an uncommitted transaction rolls back every change.
func (s *Store) beginOptimize(ctx context.Context) (*optimizeTx, error) {
	cmd := s.sqliteCommand(ctx, false)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		stdin.Close()
		stdout.Close()
		return nil, err
	}
	tx := &optimizeTx{cmd: cmd, stdin: stdin, stdout: bufio.NewReader(stdout)}
	if _, err := tx.query("PRAGMA trusted_schema=OFF;\nBEGIN IMMEDIATE;"); err != nil {
		tx.close()
		return nil, err
	}
	return tx, nil
}

func (tx *optimizeTx) close() {
	tx.stdin.Close()
	tx.cmd.Wait()
}

func (tx *optimizeTx) query(sql string) ([]map[string]any, error) {
	if _, err := io.WriteString(tx.stdin, sql+"\n.print "+endResult); err != nil {
		return nil, fmt.Errorf("memory optimize SQL write: %w", err)
	}
	var out bytes.Buffer
	for {
		line, err := tx.stdout.ReadString('\n')
		if err != nil {
			return nil, fmt.Errorf("memory optimize SQL stopped before completing the statement: %w", err)
		}
		if line == endResult {
			return decodeRows(out.Bytes())
		}
		out.WriteString(line)
	}
}
