package main

import (
	"fmt"
	"os"

	"mcpshka/internal/archlint"
)

// archlintCommand prints the cap matrix of an MCPshka tree (tightest first)
// and exits 1 on a violation; -q prints only the violations (pre-commit hook).
func archlintCommand(args []string) int {
	quiet := len(args) > 0 && args[0] == "-q"
	if quiet {
		args = args[1:]
	}
	root := "."
	if len(args) > 0 {
		root = args[0]
	}
	counts, err := archlint.CountTree(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "archlint:", err)
		return 2
	}
	if !quiet {
		for _, r := range archlint.Matrix(counts) {
			mark := "ok"
			switch {
			case r.Left < 0:
				mark = "OVER"
			case r.Left < 100:
				mark = "tight"
			}
			fmt.Printf("%-5s %6d / %-6d left %5d  %s\n", mark, r.Lines, r.Cap, r.Left, r.Name)
		}
	}
	if v := archlint.Growth(counts); len(v) > 0 {
		for _, line := range v {
			fmt.Fprintln(os.Stderr, "archlint:", line, "— move the family to its own package")
		}
		return 1
	}
	return 0
}
