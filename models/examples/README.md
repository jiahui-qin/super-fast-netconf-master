# Example YANG models

## Committed (G1 loadable minimal P0 set)

- `example-system@2026-12-25.yang` — self-contained (no imports) minimal P0
  model: typedef, grouping/uses/refine, container/presence, list/key, leaf and
  leaf-list, choice/case, identity/identityref, enumeration/bits/boolean/empty/
  decimal64/binary/union, leafref, instance-identifier, relative augment, rpc,
  top-level notification and anydata. It avoids imports (placeholder
  `address-union` uses uint16/string) so it loads before the standard model
  set is packaged. `list interface` has `max-elements 64` so the committed
  32-interface benchmark seed (`bench/data/seed.json`) is valid; the seed also
  carries the mandatory `hostname` and is checked by `bench/test_seed.py`.
  Default values in the YANG are normalized by W1 via `internal/value.Parse`
  (e.g. `default ethernet` on identityref becomes canonical
  `example-system:ethernet` in `SchemaNode.Default` with `HasDefault=true`).

  P1 constructs intentionally NOT in this file: `action`, `feature`/`if-feature`,
  `must`/`when`, `deviation`, `extension`, nested notification. Do not add them
  to `example-system` without also updating the MVP parser contract in
  `docs/ARCH.md` §7.2 (embedded models must load under MVP).

## Planned (M4 / P1, not yet committed)

- Upgrade `example-system` to import `ietf-inet-types` / `ietf-yang-types` and
  use real `inet:ipv4-address` / `inet:ipv6-address` union members and
  `yang:date-and-time`.
- `example-p1@2026-12-25.yang` — companion P1 constructs: `action ping` under
  `system/interface`, `feature qos` + `if-feature`, `must`/`when`, nested
  notification. The action's QName is **`example-p1:ping`** (it belongs to
  the module declaring it, even when placed via augment), matching the
  built-in handler constant `server.ExamplePing`.
- `example-ext@2026-12-25.yang` — extension declaration/usage + unknown
  extension tolerance fixture.
- `example-deviations@2026-12-25.yang` — deviation (not-supported/replace/add/
  delete).

## Parser requirement (MVP, docs/ARCH.md §7.2)

Whatever is committed under `models/examples` is embedded and loaded by
default. The MVP YANG parser MUST at least parse and structurally retain every
statement used in committed models (including P1 statements such as `action`,
`feature`, `must`, `when`, `anydata`, `leaf-list default`, `choice default`,
`require-instance false`, `unique`); P1 runtime semantics (feature pruning,
must/when evaluation, action invocation, nested notifications) stay P1.
`Module.Features` lists every declared feature (sorted) in MVP.
