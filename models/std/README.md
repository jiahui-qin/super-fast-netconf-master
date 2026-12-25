# Built-in standard YANG models

This directory holds the standard IETF/IANA YANG modules embedded into the
`lighty` binary. The module list and pinned revisions are specified in
`docs/research/protocol-scope.md` §4.2 and `docs/ARCH.md` §"YANG model set".

Planned P0 set:

| Module | Revision | Source |
|---|---|---|
| ietf-yang-types | 2013-07-15 | RFC 6991 |
| ietf-inet-types | 2013-07-15 | RFC 6991 |
| ietf-datastores | 2018-02-14 | RFC 8342 (P0: required by ietf-yang-library) |
| ietf-interfaces | 2018-02-20 | RFC 8343 |
| iana-if-type | 2023-01-26 | IANA / RFC 7224 |
| ietf-netconf | 2011-06-01 | RFC 6241 |
| ietf-netconf-monitoring | 2010-10-04 | RFC 6022 |
| ietf-yang-library | 2019-01-04 | RFC 8525 |
| ietf-restconf | 2017-01-26 | RFC 8040 |

## Import closure (must be complete before `models/std` ships in G1)

`ietf-datastores@2018-02-14` is P0, not P1: `ietf-yang-library@2019-01-04`
imports `ietf-yang-types`, `ietf-inet-types` and `ietf-datastores` (without
revision-date), and the yang-library datastore list uses `ds:datastore`
identities (`ietf-datastores:running`, `:candidate`, `:startup`, ...). Without
it the P0 model set fails to load (Y-01) and yang-library/netconf-state fields
cannot be synthesized (N-18/R-11/X-05). Other P0 closure edges to record/verify
when the unmodified texts are added (W7): `iana-if-type` derives from
`ietf-interfaces`, and `ietf-interfaces`/`ietf-netconf`/
`ietf-netconf-monitoring`/`ietf-restconf` may import `ietf-yang-types`/
`ietf-inet-types` (some without revision-date; resolved by the §7.2 latest/
revision-date fixed-point algorithm). W7 MUST extract every `import` statement
from the exact shipped texts, verify the transitive closure is contained in
`models/std`, and record `deps` (name + revision-date if pinned) per module in
`models/manifest.json` (X-05). No `.yang` files are committed yet; this README
keeps the directory embeddable.

Each model file must be the unmodified RFC/IANA text with a recorded source
URL and sha256 in `models/manifest.json` (added with the model milestone).
