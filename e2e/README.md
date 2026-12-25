# e2e/

Black-box end-to-end tests driving a real `bin/lighty serve` process through
real protocol clients (SSH/NETCONF and HTTP/RESTCONF). Sources and expectations
come from `docs/research/protocol-scope.md` §5, gated by the MVP/P1 table in
`docs/ARCH.md` §9.4 (authoritative; this file mirrors it).

## Build tag and execution (keeps default gates fast)

All `*_test.go` files are gated with `//go:build e2e` (package `doc.go` is tag-free so `go test ./e2e/...` remains a valid default-gate compile check). Entry point:
`bash scripts/acceptance.sh` (builds `bin/lighty` unless `--skip-build`, runs
`go test -tags=e2e -count=1 -v ./e2e/...`, and prints failing test names on
failure). Direct runs:

- E2E gate: `go test -tags=e2e ./e2e/...` or `make e2e`.
- Compile-only check: `go test -tags=e2e -run '^$' ./e2e/...`.
- Helper unit tests (no server needed): `go test -tags=e2e -run '^TestHelper' ./e2e/...`.
- Default gate (`go test ./...` / `make test`): does **not** compile or run e2e.

Tests start `bin/lighty serve` on **loopback ports reserved externally** (bind a
socket to `127.0.0.1:0`, read the assigned port, close it, then pass
`--netconf-addr 127.0.0.1:<p>` / `--restconf-addr 127.0.0.1:<q>` explicitly)
and retry with fresh ports if the server fails to bind (TOCTOU race). The CLI
contract publishes only the exact `LIGHTY READY` line on stdout and logs to
stderr — it does **not** expose the actual bound ports, so black-box e2e MUST
NOT rely on `:0` port discovery. Credentials are `admin/admin`. No host key is
configured, so tests accept the ephemeral Ed25519 host key with
`ssh.InsecureIgnoreHostKey()` (test-only).

## Files

- `harness_test.go` — port reservation, server spawn/SIGTERM cleanup, strict
  READY waiting, NETCONF SSH client (`subsystem netconf`, EOM + chunked
  framing, hello/capabilities, rpc-reply/rpc-error parsing), RESTCONF HTTP
  client (Basic auth, JSON/XML bodies, error-tag extraction), generic XML tree
  helper, `LIGHTY_BIN`/`LIGHTY_MODELS` overrides.
- `helpers_unit_test.go` — server-free unit tests for framing codecs, XML
  parser, REST error document parsing, JSON helpers, port reservation and the
  REST client against `httptest`.
- `cli_e2e_test.go` — `version`, `yang validate --models models` (single OK
  line, stable module-set-id), missing/broken model failures, usage exit codes.
- `netconf_e2e_test.go` — hello/capabilities/session-id/initial running, merge
  write + get-config readback of an example-system list entry, create/replace/
  delete + default-operation replace, lock/unlock/lock-denied session-id and
  lock release on close-session, validate/test-option/invalid-value atomicity,
  close-session and multi-session isolation, EOM + chunked + multi-chunk + UTF-8.
- `restconf_e2e_test.go` — host-meta, Basic auth 401/200, root JSON/XML; JSON
  CRUD GET/POST/PUT/PATCH/DELETE (single-element list arrays, 201/Location,
  409 resource-denied, 400 key mismatch, 404 data-missing); XML bodies and
  content negotiation (415/406, malformed XML, invalid value); query params
  `fields`, `depth`, `content`, illegal path/type/query errors.
- `cross_e2e_test.go` — RESTCONF write → NETCONF get-config read and reverse;
  graceful exit (exit 0, ports closed, stdout only READY) on SIGTERM/SIGINT.
- `optional_e2e_test.go` — best-effort checks for candidate commit/discard,
  get-schema, `example-system:reset-interface` RPC and create-subscription.
  When the server returns an unsupported error these print `SKIP` with the
  reason; with `LIGHTY_E2E_P1=1` (`scripts/acceptance.sh --p1`) they fail
  instead. Core tests never skip.

## MVP gate (must pass in G4, assigned in docs/ARCH.md §12.1)

| ID | MVP scope | Notes |
|---|---|---|
| Y-01, Y-02, Y-03, Y-04, Y-05, Y-06, Y-07, Y-08, Y-09, Y-10, Y-14 | MVP | Y-04 covers relative augment (`example-system` `augment interface`) and absolute cross-module augment (`example-augment` `/exsys:system/exsys:interface`, augmented QName module `example-augment`); Y-07 includes relative leafref `sibling-name` (`../name`) and NodeList-transparent `..`; Y-10 includes strict base64 (reject CR/LF), strict decimal64, RFC 7951 int64/uint64/decimal JSON strings; Y-07 `require-instance false` part is P1; Y-12 unknown-extension tolerance MVP, known extension parse/retain P1. |
| N-01, N-02, N-04, N-06, N-07, N-08, N-10, N-13, N-14, N-17, N-18, N-20 | MVP | N-01 includes `subsystem netconf`; N-02 both EOM and chunked; N-04 `test-option=set` must return `operation-not-supported`, test-then-set/test-only are MVP, leaf-list per-value nc:operation (ValueOps) covered; N-07 `delete-config` only supports startup (running and candidate both rejected with `operation-not-supported`); N-17 get-schema `format=yang` (yin P1); N-18 yang-library/netconf-state via StateProvider. |
| N-03 | MVP (config + synthesized state) | `<get>` returns running config merged with StateProvider state (yang-library/netconf-state); `<get-config>` config only. Subtree filter is parsed by `netconf.ParseSubtreeFilter` (permissive, not codec): must cover container, list key, empty leaf presence match (string and numeric leaf), content match, unknown schema node = no match (not error), `<filter type="xpath">` and `select` rejected. Arbitrary operational data trees are P1 (NMDA/operational). |
| N-05 | MVP stop-on-error + rollback-on-error; continue-on-error P1 | Atomic datastore validates whole edit. |
| R-01, R-02, R-04, R-05, R-07, R-08, R-09, R-10, R-11, R-12 | MVP | R-01 host-meta + `/restconf/data` XML single-root `<data>`; R-02 content matrix per docs/ARCH.md §9.2 (config-only/state-only/mixed/root/empty list; `content=config` on state-only path 404; `content=nonconfig` on config-only path with no state descendant 404; root always 200); R-04 PUT bodies per §9.2 (list entry JSON single-element array / XML single root; leaf-list/root shapes); R-09 same-encoding anydata, XML prefix≠module identityref/instance-id (`exsys:...`→`example-system:...`), instance-id double quotes/`[pos]`, **RFC 7951 int64/uint64/decimal64 JSON strings**, leafref category via resolved target; R-11 yang-library (restconf-monitoring P1). |
| R-03 | POST create MVP; RPC/action P1 | POST body exactly one child instance; duplicate POST → 409 `resource-denied` (RFC 8040 §4.4.1); 201+Location. Ask lists RESTCONF rpc as P1. |
| X-01, X-02, X-05 | MVP | X-02 must/when part P1; X-05 module metadata + get-schema + yang-library consistency (schema download P2). |
| X-04 | MVP P0 constructs; action/RPC runtime P1 | Uses built-in example handlers when P1 enabled (`example-system:reset-interface`, P1 action `example-p1:ping` — note module `example-p1`); minimal `example-system` MVP constructs now; defaults canonical (`Default="example-system:ethernet"`). |
| Y-11, Y-13 | P1 | Deviation, feature/must/when semantics (parser structurally accepts them in embedded models). |
| N-09, N-11, N-12, N-15, N-16, N-19 | P1 | confirmed-commit, YANG rpc, action, notifications/subscription, replay, NMDA — ask places rpc/notifications at P1. |
| R-03 (rpc/action), R-06, R-13, R-14 | P1 | operations POST/action, YANG Patch, SSE/streams, cross-protocol rpc/action consistency. |
| X-03 | Not applicable to MVP | In-memory datastores only; restart persistence is a P1/P2 extension (startup copy-config is MVP). |

Note: this suite currently implements the acceptance items requested for this
workstream (core NETCONF/RESTCONF/cross/error/cleanup flows plus best-effort
commit/discard/get-schema/rpc/notification). Additional §9.4 items (subtree
filter matrix, YANG 1.1 construction matrix, R-09 value vectors,
delete-config/copy-config, kill-session, StateProvider/yang-library checks)
remain to be added as their protocol components land.
