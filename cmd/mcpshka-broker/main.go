package main

import (
	"context"
	"fmt"
	"os"

	"mcpshka/internal/rootbroker"
)

func main() {
	if os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "mcpshka-broker must run as root")
		os.Exit(1)
	}
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "usage: mcpshka-broker <systemctl|journalctl|docker> <args...>")
		os.Exit(2)
	}
	cfg, err := rootbroker.LoadConfig(rootbroker.ConfigPathFromEnv())
	if err != nil {
		fmt.Fprintln(os.Stderr, "broker config:", err)
		os.Exit(1)
	}
	out, err := rootbroker.Run(context.Background(), cfg, os.Args[1], os.Args[2:])
	if len(out) > 0 {
		_, _ = os.Stdout.Write(out)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "broker:", err)
		os.Exit(1)
	}
}
