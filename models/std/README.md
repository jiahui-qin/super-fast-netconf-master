# Built-in standard YANG models

This directory holds the standard IETF/IANA YANG modules embedded into the
`lighty` binary. The module list and pinned revisions are specified in
`docs/research/protocol-scope.md` §4.2 and `docs/ARCH.md` §"YANG model set".

Planned P0 set:

| Module | Revision | Source |
|---|---|---|
| ietf-yang-types | 2013-07-15 | RFC 6991 |
| ietf-inet-types | 2013-07-15 | RFC 6991 |
| ietf-interfaces | 2018-02-20 | RFC 8343 |
| iana-if-type | 2023-01-26 | IANA / RFC 7224 |
| ietf-netconf | 2011-06-01 | RFC 6241 |
| ietf-netconf-monitoring | 2010-10-04 | RFC 6022 |
| ietf-yang-library | 2019-01-04 | RFC 8525 |
| ietf-restconf | 2017-01-26 | RFC 8040 |

Each model file must be the unmodified RFC/IANA text with a recorded source
URL and sha256 in `models/manifest.json` (added with the model milestone).
No `.yang` files are committed yet; this README keeps the directory embeddable.
