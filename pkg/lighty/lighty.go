// Package lighty is the public embeddable Go SDK of lighty-go.
//
// The minimal embedding is about five lines:
//
//	node, err := lighty.Start(ctx, lighty.Config{
//		Models:       []string{"models"},
//		NetconfAddr:  "127.0.0.1:8300",
//		RestconfAddr: "127.0.0.1:8181",
//		Username:     "admin",
//		Password:     "admin",
//	})
//	if err != nil { return err }
//	defer node.Close(context.Background())
//
// Start returns once both protocol servers are ready to accept connections.
//
// MVP SDK boundary (docs/ARCH.md §11.5): the public SDK starts/stops a node and
// reports the actual bound addresses (including ephemeral ":0" ports). Public
// accessors for schema/datastore data, RPC registration and notification
// emission are P1; until then in-repo tests/e2e can use server.Runtime.Services
// and Runtime.RPC/Notifier internally. Config.Logger is passed through to the
// runtime; Config.DisableAuth is the only way to disable authentication.
//
// Status: foundation stub (Start reaches server.New, which is a stub).
package lighty

import (
	"context"
	"fmt"
	"log/slog"

	"lighty-go/internal/server"
)

// Version is the semantic version printed by "lighty version" and exposed to
// embedders. Overridden at build time with -ldflags "-X lighty-go/pkg/lighty.Version=...".
const Version = "0.1.0-dev"

// Default listen addresses and credentials matching the CLI contract.
const (
	DefaultNetconfAddr  = "127.0.0.1:8300"
	DefaultRestconfAddr = "127.0.0.1:8181"
	DefaultUsername     = "admin"
	DefaultPassword     = "admin"
)

// Config configures an embedded lighty node.
//
// Defaults: empty NetconfAddr/RestconfAddr select DefaultNetconfAddr /
// DefaultRestconfAddr. When DisableAuth is false and BOTH Username and
// Password are empty they default to admin/admin; setting only one of them is
// an error. Set DisableAuth=true to disable authentication (the only supported
// way); Username/Password are then ignored. Logger nil means slog.Default().
type Config struct {
	Models       []string
	NetconfAddr  string
	RestconfAddr string
	Username     string
	Password     string
	// DisableAuth disables NETCONF password auth and RESTCONF Basic auth.
	DisableAuth bool
	// HostKeyPath optionally points to a PEM-encoded SSH private key; empty
	// generates an ephemeral Ed25519 host key.
	HostKeyPath string
	Logger      *slog.Logger
}

func normalizeConfig(cfg Config) (Config, error) {
	if cfg.NetconfAddr == "" {
		cfg.NetconfAddr = DefaultNetconfAddr
	}
	if cfg.RestconfAddr == "" {
		cfg.RestconfAddr = DefaultRestconfAddr
	}
	if !cfg.DisableAuth {
		switch {
		case cfg.Username == "" && cfg.Password == "":
			cfg.Username = DefaultUsername
			cfg.Password = DefaultPassword
		case cfg.Username == "" || cfg.Password == "":
			return cfg, fmt.Errorf("lighty: username and password must both be set, or set DisableAuth")
		}
	}
	return cfg, nil
}

// Node is a running lighty node.
type Node struct {
	rt           *server.Runtime
	netconfAddr  string
	restconfAddr string
}

// Start loads models, starts the NETCONF and RESTCONF servers, and returns
// once both listeners are ready. ctx bounds startup only; use Close to stop.
func Start(ctx context.Context, cfg Config) (*Node, error) {
	cfg, err := normalizeConfig(cfg)
	if err != nil {
		return nil, err
	}
	rt, err := server.New(server.Config{
		Models:       cfg.Models,
		NetconfAddr:  cfg.NetconfAddr,
		RestconfAddr: cfg.RestconfAddr,
		Username:     cfg.Username,
		Password:     cfg.Password,
		DisableAuth:  cfg.DisableAuth,
		HostKeyPath:  cfg.HostKeyPath,
		Logger:       cfg.Logger,
	})
	if err != nil {
		return nil, fmt.Errorf("lighty: start: %w", err)
	}
	if err := rt.Start(ctx); err != nil {
		_ = rt.Close(context.Background())
		return nil, fmt.Errorf("lighty: start: %w", err)
	}
	// Report the actual bound addresses (important for ":0" ephemeral ports),
	// not the configured strings.
	return &Node{
		rt:           rt,
		netconfAddr:  rt.NetconfAddr(),
		restconfAddr: rt.RestconfAddr(),
	}, nil
}

// Close gracefully stops the node. It is safe to call more than once.
func (n *Node) Close(ctx context.Context) error {
	if n == nil || n.rt == nil {
		return nil
	}
	return n.rt.Close(ctx)
}

// NetconfAddr returns the actual bound NETCONF listen address after Start.
func (n *Node) NetconfAddr() string {
	if n == nil {
		return ""
	}
	if n.netconfAddr != "" {
		return n.netconfAddr
	}
	if n.rt != nil {
		return n.rt.NetconfAddr()
	}
	return ""
}

// RestconfAddr returns the actual bound RESTCONF listen address after Start.
func (n *Node) RestconfAddr() string {
	if n == nil {
		return ""
	}
	if n.restconfAddr != "" {
		return n.restconfAddr
	}
	if n.rt != nil {
		return n.rt.RestconfAddr()
	}
	return ""
}
