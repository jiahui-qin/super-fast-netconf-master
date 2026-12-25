package server

import (
	"crypto/sha256"
	"crypto/subtle"

	"lighty-go/internal/api"
)

// staticAuthenticator is the single-user password authenticator built from
// server.Config credentials. It is the only Authenticator implementation:
// internal/server constructs it and passes it to the protocol packages solely
// through Services.Auth (docs/ARCH.md §2.3/§3.5).
//
// Comparing SHA-256 digests with subtle.ConstantTimeCompare keeps the
// comparison constant-time even when the supplied username/password have a
// different length from the configured ones.
type staticAuthenticator struct {
	userHash [sha256.Size]byte
	passHash [sha256.Size]byte
}

var _ api.Authenticator = (*staticAuthenticator)(nil)

func newStaticAuthenticator(username, password string) api.Authenticator {
	return &staticAuthenticator{
		userHash: sha256.Sum256([]byte(username)),
		passHash: sha256.Sum256([]byte(password)),
	}
}

// Authenticate reports whether username and password match the configured
// credentials. Both comparisons always run.
func (a *staticAuthenticator) Authenticate(username, password string) bool {
	if a == nil {
		return false
	}
	uh := sha256.Sum256([]byte(username))
	ph := sha256.Sum256([]byte(password))
	userOK := subtle.ConstantTimeCompare(uh[:], a.userHash[:]) == 1
	passOK := subtle.ConstantTimeCompare(ph[:], a.passHash[:]) == 1
	return userOK && passOK
}
