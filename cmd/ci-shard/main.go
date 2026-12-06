package main

import (
	"context"
	"encoding/json"
	"fmt"
	"mcpshka/internal/distributedci"
	"os"
	"strconv"
	"time"
)

func main() {
	if len(os.Args) >= 2 {
		switch os.Args[1] {
		case "plan":
			os.Exit(runPackagePlan(os.Args[2:]))
		case "moshub":
			if len(os.Args) != 2 {
				os.Exit(2)
			}
			os.Exit(runMosHub())
		case "build-matrix":
			os.Exit(runBuildMatrix(os.Args[2:]))
		case "source-digest":
			os.Exit(runSourceDigest(os.Args[2:]))
		}
	}
	if len(os.Args) == 2 && os.Args[1] == "affected" {
		// Sealed integration gate over the root-selected packages (S5.FAST.3).
		os.Exit(distributedci.RunAffected(context.Background(), os.Getenv(distributedci.AffectedEnv), os.Stdout))
	}
	if len(os.Args) == 2 && (os.Args[1] == "sourcecraft" || os.Args[1] == "sourcecraft-start") || len(os.Args) == 5 && os.Args[1] == "push" {
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Minute)
		defer cancel()
		run := distributedci.SourceCraftWorker
		if os.Args[1] == "sourcecraft-start" {
			run = distributedci.SourceCraftStarted
		}
		var o distributedci.Observation
		var e error
		if os.Args[1] == "push" {
			id, parseErr := strconv.ParseInt(os.Args[4], 10, 64)
			if parseErr != nil || id <= 0 {
				os.Exit(2)
			}
			o, e = distributedci.PushWorker(ctx, ".", os.Args[3], os.Args[2], id, false)
		} else {
			o, e = run(ctx, ".", os.Getenv("SOURCECRAFT_COMMIT_REF"))
		}
		if e != nil {
			fmt.Fprintln(os.Stderr, "CI shard identity or inventory invalid")
			os.Exit(2)
		}
		b, _ := json.Marshal(o)
		if os.WriteFile("report.json", b, 0644) != nil {
			os.Exit(2)
		}
		fmt.Println(distributedci.ResultMarker + string(b))
		printFailure(o)
		// Keep the SourceCraft artifact available for CODE_FAIL and INFRA_FAIL too.
		if os.Args[1] == "push" && o.State != "PASS" {
			os.Exit(1)
		}
		return
	}

	if len(os.Args) != 8 && !(len(os.Args) == 9 && os.Args[2] == "module") {
		fmt.Fprintln(os.Stderr, "ci-shard requires shard provider commit tree snapshot plan-hash run-id")
		os.Exit(2)
	}
	n, e := strconv.Atoi(os.Args[1])
	if e != nil {
		os.Exit(2)
	}
	id, e := strconv.ParseInt(os.Args[7], 10, 64)
	if e != nil {
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Minute)
	defer cancel()
	o, e := distributedci.Worker(ctx, ".", n, os.Args[2], os.Args[3], os.Args[4], os.Args[5], os.Args[6], id, os.Args[8:]...)
	if e != nil {
		fmt.Fprintln(os.Stderr, "CI shard identity or inventory invalid")
		os.Exit(2)
	}
	b, _ := json.Marshal(o)
	// The H96 module shard runs in a read-only sealed workspace and reports
	// through the result marker only (01.12: a 22-minute PASS was lost to a
	// silent exit 2 on report.json).
	if os.Args[2] != "module" && os.WriteFile("report.json", b, 0644) != nil {
		fmt.Fprintln(os.Stderr, "CI shard report.json not written")
		os.Exit(2)
	}
	fmt.Println(distributedci.ResultMarker + string(b))
	printFailure(o)
	if o.State != "PASS" {
		os.Exit(1)
	}
}

// printFailure puts failing test output into the CI log: the report keeps only
// package names, and «CODE_FAIL» without a reason cannot be fixed.
func printFailure(o distributedci.Observation) {
	if o.Failure != "" {
		fmt.Fprintln(os.Stderr, "MCPSHKA_SHARD_FAILURE begin\n"+o.Failure+"\nMCPSHKA_SHARD_FAILURE end")
	}
}
