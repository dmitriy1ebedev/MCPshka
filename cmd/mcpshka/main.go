package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"mcpshka/internal/mcpserver"
	"mcpshka/internal/policy"
	"mcpshka/internal/systeminfo"
	"mcpshka/internal/verify"
)

func main() {
	cmd := "mcp-stdio"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch cmd {
	case "mcp-stdio":
		if err := mcpserver.RunStdio(ctx); err != nil && err != context.Canceled {
			log.Fatal(err)
		}
	case "mcp-http":
		addr := os.Getenv("MCPSHKA_HTTP_ADDR")
		token := os.Getenv("MCPSHKA_TOKEN")
		if err := mcpserver.RunHTTP(ctx, addr, token); err != nil && err != context.Canceled {
			log.Fatal(err)
		}
	case "status":
		info, err := systeminfo.Read()
		if err != nil {
			log.Fatal(err)
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(info); err != nil {
			log.Fatal(err)
		}
	case "verify-production":
		result, err := verify.New(policy.Default()).Verify(ctx, "/root/repos/mcpshka", mcpserver.Version)
		if err != nil {
			log.Fatal(err)
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(result); err != nil {
			log.Fatal(err)
		}
		if !result.OK {
			os.Exit(1)
		}
	case "version":
		fmt.Printf("mcpshka %s\n", mcpserver.Version)
	default:
		fmt.Fprintf(os.Stderr, "usage: mcpshka [mcp-stdio|mcp-http|status|verify-production|version]\n")
		os.Exit(2)
	}
}
