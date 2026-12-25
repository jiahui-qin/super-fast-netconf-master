// Command loadgen is lighty-go's built-in load generator used by
// scripts/bench.sh.
//
// Contract (docs/ARCH.md §10.3, bench/README.md):
//   - netconf: opens --workers persistent SSH sessions with password auth and
//     channel `subsystem netconf` (RFC 6242 §4.1), reads the server hello
//     (EOM framed), sends a client hello advertising base:1.0 AND base:1.1
//     (chunked framing is then used), then sends get-config (source=running,
//     no filter) synchronously, one outstanding request per session, for
//     --duration after --warmup. The default ephemeral server host key is
//     accepted with ssh.InsecureIgnoreHostKey() (benchmark-only).
//   - restconf: --workers HTTP/1.1 keep-alive workers with HTTP Basic auth
//     GET --path with Accept: application/yang-data+json for --duration after
//     --warmup.
//   - stdout carries exactly one result line:
//     rps=<float> ok=<n> errors=<n> seconds=<s>
//     Diagnostics go to stderr.
//   - exit 0 only when errors == 0 and at least one request succeeded;
//     exit 1 otherwise; exit 2 on usage errors.
//
// Status: foundation stub (W8 implements; mutually agreed with W4 NETCONF
// transport: subsystem netconf + chunked after hello, see docs/ARCH.md §12.1).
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
	// Reference flags so the stub compiles and documents the intended surface.
	_, _, _, _, _, _ = *protocol, *target, *path, *workers, *warmup, *duration
	_, _ = *username, *password
	fmt.Fprintln(os.Stderr, "loadgen: not implemented (foundation stub)")
	os.Exit(2)
}
