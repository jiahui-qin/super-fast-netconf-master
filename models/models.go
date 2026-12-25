// Package models embeds lighty-go's built-in YANG model set into the binary.
//
// Directory layout (fixed by docs/ARCH.md):
//   - std/      standard IETF/IANA modules plus lighty-go service modules
//   - examples/ example-system and companion example modules
//
// Every *.yang file under these directories is embedded automatically.
// Additional or overriding modules are loaded at runtime from directories
// passed via --models / Config.Models.
package models

import "embed"

// Builtin contains the embedded standard and example YANG modules.
//
//go:embed std examples
var Builtin embed.FS
