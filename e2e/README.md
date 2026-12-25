# e2e/

Black-box end-to-end tests driving a real `bin/lighty serve` process through
real protocol clients (SSH/NETCONF and HTTP/RESTCONF), as required by
`docs/research/protocol-scope.md` §5. Tests are not wired yet; this directory
fixes where they will live.

Planned contents:

- `harness_test.go` — start `lighty` on ephemeral loopback ports, wait for
  `LIGHTY READY`, tear down on SIGTERM; helpers for an SSH NETCONF client
  (`golang.org/x/crypto/ssh`) and an HTTP RESTCONF client (`net/http`).
- `yang_e2e_test.go` — Y-01…Y-14 (model load, grouping/uses, augment, choice,
  identityref, leafref, union, types, deviation, extension, feature/must/when,
  1.0/1.1 mix).
- `netconf_e2e_test.go` — N-01…N-20 (hello, EOM/chunked framing, get/get-config,
  edit-config operations and error-options, locks, copy/delete-config,
  candidate/commit/discard, validate, rpc, close/kill-session, get-schema,
  yang-library, notifications).
- `restconf_e2e_test.go` — R-01…R-14 (discovery, CRUD, content negotiation,
  query parameters, error model, yang-library, auth, streams/SSE, rpc/actions).
- `cross_e2e_test.go` — X-01…X-05 (cross-protocol reads/writes, validation
  atomicity, restart/startup, example smoke, model manifest).

Until the protocol stacks land, `go build ./...` ignores this directory.
