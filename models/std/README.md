# Built-in standard YANG models

Standard IETF/IANA modules embedded into the `lighty` binary via
`models.Builtin` (`models.go`). Each file is the unmodified module text from the
authoritative source; hashes, sources and dependencies are recorded in
`../manifest.json`.

| Module | Revision | Source |
|---|---|---|
| ietf-yang-types | 2013-07-15 | RFC 6991 |
| ietf-inet-types | 2013-07-15 | RFC 6991 |
| ietf-datastores | 2018-02-14 | RFC 8342 |
| ietf-interfaces | 2018-02-20 | RFC 8343 |
| ietf-ip | 2018-02-22 | RFC 8344 |
| iana-if-type | 2023-01-26 | IANA ifType registry (RFC 7224) |
| ietf-netconf | 2011-06-01 | RFC 6241 |
| ietf-netconf-monitoring | 2010-10-04 | RFC 6022 |
| ietf-yang-library | 2019-01-04 | RFC 8525 |
| ietf-restconf | 2017-01-26 | RFC 8040 |

`ietf-yang-library@2019-01-04` is the active revision (docs/ARCH.md §7.3): it
imports `ietf-datastores` and its datastore list uses `ds:running`/`ds:candidate`/
`ds:startup` identities, so `ietf-datastores@2018-02-14` is part of the P0
closure. `ietf-ip@2018-02-22` is shipped as requested by the application
milestone (ARCH lists it as P1 content); it is consistent with the
interfaces/inet/yang-types modules above.

## Import closure (verified on the shipped texts)

```
ietf-interfaces         -> ietf-yang-types
ietf-ip                 -> ietf-interfaces, ietf-inet-types, ietf-yang-types
iana-if-type            -> ietf-interfaces
ietf-netconf            -> ietf-inet-types
ietf-netconf-monitoring -> ietf-yang-types, ietf-inet-types
ietf-yang-library       -> ietf-yang-types, ietf-inet-types, ietf-datastores
ietf-yang-types, ietf-inet-types, ietf-datastores, ietf-restconf -> (none)
```

All imports resolve within `models/std` (no revision-date pins). Module metadata
is consumed by `internal/server`'s synthesized `ietf-yang-library:yang-library`
and `ietf-netconf-monitoring:netconf-state` state trees (docs/ARCH.md §7.3).

Sources: the YangModels/yang mirror (standard/ietf/RFC and standard/iana),
cross-checked against the corresponding rfc-editor.org RFC texts. See
`../manifest.json` for the exact `source` and `sha256` of every file.
