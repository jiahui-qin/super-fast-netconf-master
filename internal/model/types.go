// Package model defines the shared, frozen data types of lighty-go:
// YANG schema nodes, typed values, data trees, paths, edit operations,
// errors, and runtime events.
//
// Design rules for this package:
//   - It depends only on the Go standard library.
//   - It must never import another lighty-go package.
//   - Every other internal package may import it; changes here are contract
//     changes and require updating docs/ARCH.md.
package model

import (
	"fmt"
	"strings"
)

// QName identifies a YANG node or identity by module name and local name.
// The module *name* (not prefix or namespace) is used so the runtime
// representation is unambiguous; codecs resolve namespaces and prefixes from
// Schema.
type QName struct {
	Module string
	Name   string
}

// String renders the QName as "module:name", or "name" when Module is empty.
func (q QName) String() string {
	if q.Module == "" {
		return q.Name
	}
	return q.Module + ":" + q.Name
}

// IsZero reports whether q is the zero QName.
func (q QName) IsZero() bool { return q.Module == "" && q.Name == "" }

// ParseQName parses "module:name" or "name" (empty module).
func ParseQName(s string) (QName, error) {
	if s == "" {
		return QName{}, fmt.Errorf("empty qname")
	}
	if i := strings.IndexByte(s, ':'); i >= 0 {
		if i == 0 || i == len(s)-1 || strings.IndexByte(s[i+1:], ':') >= 0 {
			return QName{}, fmt.Errorf("invalid qname %q", s)
		}
		return QName{Module: s[:i], Name: s[i+1:]}, nil
	}
	return QName{Name: s}, nil
}

// Datastore identifies one of the three configuration datastores.
type Datastore string

const (
	Running   Datastore = "running"
	Candidate Datastore = "candidate"
	Startup   Datastore = "startup"
)

// String returns the datastore name.
func (d Datastore) String() string { return string(d) }

// Valid reports whether d is one of Running, Candidate or Startup.
func (d Datastore) Valid() bool {
	return d == Running || d == Candidate || d == Startup
}

// SessionID identifies a protocol session that owns datastore locks.
//
// NETCONF sessions use the decimal protocol session-id as text ("1", "2", ...).
// RESTCONF uses "restconf". The empty SessionID is the system session: it
// bypasses lock ownership checks and cannot acquire a lock.
type SessionID string

// SystemSession is the lock-bypassing session used for internal operations.
const SystemSession SessionID = ""

// Encoding is a wire encoding understood by codecs.
type Encoding string

const (
	EncodingXML  Encoding = "xml"
	EncodingJSON Encoding = "json"
)

// Valid reports whether e is XML or JSON.
func (e Encoding) Valid() bool { return e == EncodingXML || e == EncodingJSON }

// ContentFilter selects configuration versus state data.
type ContentFilter uint8

const (
	// ContentAll includes config true and config false nodes.
	ContentAll ContentFilter = iota
	// ContentConfig includes only config true nodes.
	ContentConfig
	// ContentNonConfig includes only config false nodes.
	ContentNonConfig
)
