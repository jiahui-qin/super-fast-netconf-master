// Command lighty is the single-binary CLI of lighty-go.
//
// Fixed CLI contract (docs/ARCH.md §11):
//
//	lighty serve [--models <dir>] --netconf-addr 127.0.0.1:8300 \
//	    --restconf-addr 127.0.0.1:8181 --username admin --password admin \
//	    [--host-key <pem>]
//	    Loads the embedded models plus optional <dir>, starts NETCONF and RESTCONF,
//	    prints exactly "LIGHTY READY" to stdout once both listeners are
//	    ready, then blocks until SIGINT/SIGTERM and shuts down gracefully.
//	lighty yang validate --models <dir>
//	    Loads and compiles the embedded models plus <dir>; prints
//	    "OK modules=<n> module-set-id=<id>" to stdout, exit 0, or diagnostics
//	    to stderr, exit 1.
//	lighty version
//	    Prints "lighty <version>" to stdout, exit 0.
//
// Exit codes: 0 success, 1 runtime/validation failure, 2 usage error.
// Logs and diagnostics go to stderr; stdout carries only the contract lines.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"lighty-go/internal/yang"
	"lighty-go/pkg/lighty"
)

const usageText = `usage:
  lighty serve [--models <dir>] [--netconf-addr 127.0.0.1:8300] [--restconf-addr 127.0.0.1:8181] [--username admin] [--password admin] [--host-key <pem>]
  lighty yang validate --models <dir>
  lighty version
`

// Test seams. Production uses the real SDK and YANG registry; tests replace
// these to check the CLI contract without binding sockets or parsing YANG.
var (
	startController = func(ctx context.Context, cfg lighty.Config) (nodeController, error) {
		return lighty.StartContext(ctx, cfg)
	}
	loadModels = func(dirs ...string) (modules int, moduleSetID string, err error) {
		reg := yang.NewRegistry()
		if err := reg.Load(dirs...); err != nil {
			return 0, "", err
		}
		schema := reg.Schema()
		if schema == nil {
			return 0, "", errors.New("schema loader returned nil schema")
		}
		return len(schema.Modules), schema.ModuleSetID, nil
	}
	notifyContext = signal.NotifyContext
)

// nodeController is the subset of *lighty.Controller the serve command drives.
type nodeController interface {
	Stop(ctx context.Context) error
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usageText)
		return 2
	}
	switch args[0] {
	case "version":
		if len(args) != 1 {
			fmt.Fprintln(stderr, "lighty version: unexpected arguments")
			return 2
		}
		fmt.Fprintf(stdout, "lighty %s\n", lighty.Version)
		return 0
	case "serve":
		return runServe(args[1:], stdout, stderr)
	case "yang":
		return runYang(args[1:], stdout, stderr)
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usageText)
		return 0
	default:
		fmt.Fprintf(stderr, "lighty: unknown command %q\n", args[0])
		fmt.Fprint(stderr, usageText)
		return 2
	}
}

func runServe(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usageText) }

	var models, netconfAddr, restconfAddr, username, password, hostKey string
	fs.StringVar(&models, "models", "", "directory with additional YANG modules (*.yang, recursive)")
	fs.StringVar(&netconfAddr, "netconf-addr", lighty.DefaultNetconfAddr, "NETCONF over SSH listen address")
	fs.StringVar(&restconfAddr, "restconf-addr", lighty.DefaultRestconfAddr, "RESTCONF HTTP listen address")
	fs.StringVar(&username, "username", lighty.DefaultUsername, "NETCONF/RESTCONF username")
	fs.StringVar(&password, "password", lighty.DefaultPassword, "NETCONF/RESTCONF password")
	fs.StringVar(&hostKey, "host-key", "", "SSH host private key file (PEM); ephemeral key when empty")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "lighty serve: unexpected arguments: %v\n", fs.Args())
		return 2
	}
	if username == "" || password == "" {
		fmt.Fprintln(stderr, "lighty serve: --username and --password must be non-empty")
		return 2
	}
	if models != "" {
		fi, statErr := os.Stat(models)
		if statErr != nil || !fi.IsDir() {
			fmt.Fprintf(stderr, "lighty serve: --models %q must be an existing directory\n", models)
			return 1
		}
	}

	cfg := lighty.Config{
		NetconfAddr:  netconfAddr,
		RestconfAddr: restconfAddr,
		Username:     username,
		Password:     password,
		HostKeyPath:  hostKey,
	}
	if models != "" {
		cfg.Models = []string{models}
	}

	// Start the node first so signal.Notify's cold-path initialization is off
	// the listener-binding critical path; signals are still installed before
	// READY is published.
	ctrl, err := startController(context.Background(), cfg)
	if err != nil {
		fmt.Fprintf(stderr, "lighty serve: %v\n", err)
		return 1
	}
	ctx, stop := notifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Contract: this exact line is the readiness signal consumed by scripts
	// and benchmarks. stdout must contain nothing else.
	fmt.Fprintln(stdout, "LIGHTY READY")

	<-ctx.Done()
	stop() // restore default signal handling so a second signal terminates immediately

	shutdownCtx, cancel := context.WithTimeout(context.Background(), lighty.DefaultShutdownTimeout)
	defer cancel()
	if err := ctrl.Stop(shutdownCtx); err != nil {
		fmt.Fprintf(stderr, "lighty serve: shutdown: %v\n", err)
		return 1
	}
	return 0
}

func runYang(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "validate" {
		fmt.Fprintln(stderr, "usage: lighty yang validate --models <dir>")
		return 2
	}
	fs := flag.NewFlagSet("yang validate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprintln(stderr, "usage: lighty yang validate --models <dir>") }

	var models string
	fs.StringVar(&models, "models", "", "directory with YANG modules (*.yang, recursive); required")
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 || models == "" {
		fmt.Fprintln(stderr, "lighty yang validate: --models <dir> is required")
		return 2
	}
	if fi, statErr := os.Stat(models); statErr != nil || !fi.IsDir() {
		fmt.Fprintf(stderr, "lighty yang validate: --models %q must be an existing directory\n", models)
		return 1
	}

	n, id, err := loadModels(models)
	if err != nil {
		fmt.Fprintf(stderr, "lighty yang validate: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "OK modules=%d module-set-id=%s\n", n, id)
	return 0
}
