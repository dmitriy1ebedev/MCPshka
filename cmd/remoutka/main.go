package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"

	"remoutka/internal/mcpserver"
	"remoutka/internal/systeminfo"
)

func main() {
	cmd := "mcp-stdio"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}

	switch cmd {
	case "mcp-stdio":
		if err := mcpserver.RunStdio(context.Background()); err != nil {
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
		fmt.Fprintf(os.Stderr, "usage: remoutka [mcp-stdio|status|version]\n")
		os.Exit(2)
	}
}
