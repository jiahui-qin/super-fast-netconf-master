// Command loadgen is lighty-go's built-in load generator used by
// scripts/bench.sh.
//
// Contract (see docs/ARCH.md §Benchmark):
//   - netconf: opens --workers persistent NETCONF-over-SSH sessions and sends
//     get-config (source=running, no filter) synchronously, one outstanding
//     request per session, for --duration after --warmup.
//   - restconf: --workers HTTP/1.1 keep-alive workers GET --path with
//     Accept: application/yang-data+json for --duration after --warmup.
//   - stdout carries exactly one result line:
//     rps=<float> ok=<n> errors=<n> seconds=<s>
//     Diagnostics go to stderr.
//   - exit 0 only when errors == 0 and at least one request succeeded;
//     exit 1 otherwise; exit 2 on usage errors.
//
// Status: foundation stub.
package main

import (
	"flag"
	"fmt"
	"os"
	"time"
)

func main() {
	fs := flag.NewFlagSet("loadgen", flag.ContinueOnError)
	protocol := fs.String("protocol", "restconf", "protocol to load: restconf or netconf")
	target := fs.String("target", "127.0.0.1:18181", "server host:port")
	path := fs.String("path", "/restconf/data/example-system:system", "RESTCONF GET path")
	workers := fs.Int("workers", 16, "concurrent workers (sessions / keep-alive connections)")
	warmup := fs.Duration("warmup", 2*time.Second, "warmup duration before measuring")
	duration := fs.Duration("duration", 10*time.Second, "measurement duration")
	username := fs.String("username", "admin", "username")
	password := fs.String("password", "admin", "password")
	if err := fs.Parse(os.Args[1:]); err != nil {
		os.Exit(2)
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "loadgen: unexpected arguments")
		os.Exit(2)
	}
	// Reference flags so the stub compiles with -unused disabled and documents
	// the intended surface for the benchmark milestone.
	_, _, _, _, _, _ = *protocol, *target, *path, *workers, *warmup, *duration
	_, _ = *username, *password
	fmt.Fprintln(os.Stderr, "loadgen: not implemented (foundation stub)")
	os.Exit(2)
}
