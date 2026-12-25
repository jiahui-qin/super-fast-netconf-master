//go:build e2e

// Package e2e holds lighty-go's black-box end-to-end tests. Files in this
// directory are gated behind the "e2e" build tag so the default `go test ./...`
// gate stays fast and deterministic; run them with:
//
//	go test -tags=e2e ./e2e/...
//	make e2e
//
// See e2e/README.md for the MVP/P1 gate classification and planned cases.
package e2e
