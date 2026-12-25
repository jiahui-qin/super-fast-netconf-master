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
// Status: foundation stub. The public surface is intentionally small in this
// round; data/RPC accessors are added when the datastore and RPC layers land,
// using public types declared in this package (never internal types).
package lighty

import (
	"context"
	"fmt"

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

// Config configures an embedded lighty node. Zero values select the defaults
// above. Models is an optional list of directories with additional/override
// YANG modules; the embedded standard model set is always loaded.
type Config struct {
	Models       []string
	NetconfAddr  string
	RestconfAddr string
	Username     string
	Password     string
	// HostKeyPath optionally points to a PEM-encoded SSH private key; empty
	// generates an ephemeral Ed25519 host key.
	HostKeyPath string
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
	if cfg.NetconfAddr == "" {
		cfg.NetconfAddr = DefaultNetconfAddr
	}
	if cfg.RestconfAddr == "" {
		cfg.RestconfAddr = DefaultRestconfAddr
	}
	if cfg.Username == "" {
		cfg.Username = DefaultUsername
	}
	if cfg.Password == "" {
		cfg.Password = DefaultPassword
	}
	rt, err := server.New(server.Config{
		Models:       cfg.Models,
		NetconfAddr:  cfg.NetconfAddr,
		RestconfAddr: cfg.RestconfAddr,
		Username:     cfg.Username,
		Password:     cfg.Password,
		HostKeyPath:  cfg.HostKeyPath,
	})
	if err != nil {
		return nil, fmt.Errorf("lighty: start: %w", err)
	}
	if err := rt.Start(ctx); err != nil {
		_ = rt.Close(context.Background())
		return nil, fmt.Errorf("lighty: start: %w", err)
	}
	return &Node{
		rt:           rt,
		netconfAddr:  cfg.NetconfAddr,
		restconfAddr: cfg.RestconfAddr,
	}, nil
}

// Close gracefully stops the node. It is safe to call more than once.
func (n *Node) Close(ctx context.Context) error {
	if n == nil || n.rt == nil {
		return nil
	}
	return n.rt.Close(ctx)
}

// NetconfAddr returns the configured NETCONF listen address.
func (n *Node) NetconfAddr() string {
	if n == nil {
		return ""
	}
	return n.netconfAddr
}

// RestconfAddr returns the configured RESTCONF listen address.
func (n *Node) RestconfAddr() string {
	if n == nil {
		return ""
	}
	return n.restconfAddr
}
