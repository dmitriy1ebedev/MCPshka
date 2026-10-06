package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"remoutka/internal/mcpserver"
	"remoutka/internal/systeminfo"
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
		addr := os.Getenv("REMOUTKA_HTTP_ADDR")
		token := os.Getenv("REMOUTKA_TOKEN")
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
	case "version":
		fmt.Printf("remoutka %s\n", mcpserver.Version)
	default:
		fmt.Fprintf(os.Stderr, "usage: remoutka [mcp-stdio|mcp-http|status|version]\n")
		os.Exit(2)
	}
}
