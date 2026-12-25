package model

import (
	"errors"
	"fmt"
)

// ErrorType is the RFC 6241 / RFC 8040 error-type.
type ErrorType string

const (
	ErrorTypeTransport   ErrorType = "transport"
	ErrorTypeRPC         ErrorType = "rpc"
	ErrorTypeProtocol    ErrorType = "protocol"
	ErrorTypeApplication ErrorType = "application"
)

// ErrorSeverity is the RFC 6241 error-severity.
type ErrorSeverity string

const (
	SeverityError   ErrorSeverity = "error"
	SeverityWarning ErrorSeverity = "warning"
)

// ErrorTag is the RFC 6241 / RFC 8040 error-tag.
type ErrorTag string

const (
	TagInUse                 ErrorTag = "in-use"
	TagInvalidValue          ErrorTag = "invalid-value"
	TagTooBig                ErrorTag = "too-big"
	TagMissingAttribute      ErrorTag = "missing-attribute"
	TagBadAttribute          ErrorTag = "bad-attribute"
	TagUnknownAttribute      ErrorTag = "unknown-attribute"
	TagMissingElement        ErrorTag = "missing-element"
	TagBadElement            ErrorTag = "bad-element"
	TagUnknownElement        ErrorTag = "unknown-element"
	TagUnknownNamespace      ErrorTag = "unknown-namespace"
	TagAccessDenied          ErrorTag = "access-denied"
	TagLockDenied            ErrorTag = "lock-denied"
	TagResourceDenied        ErrorTag = "resource-denied"
	TagRollbackFailed        ErrorTag = "rollback-failed"
	TagDataExists            ErrorTag = "data-exists"
	TagDataMissing           ErrorTag = "data-missing"
	TagOperationNotSupported ErrorTag = "operation-not-supported"
	TagOperationFailed       ErrorTag = "operation-failed"
	TagMalformedMessage      ErrorTag = "malformed-message"
)

// InfoSessionID is the model.Error.Info key carrying the lock owner session-id
// for lock-denied errors.
const InfoSessionID = "session-id"

// Error is a protocol-visible error shared by all layers.
//
// Datastore, codec, and RPC implementations return *Error (directly or wrapped)
// so that NETCONF/RESTCONF layers can map it to rpc-error or the RFC 8040 error
// document without guessing. Type and Tag determine the wire representation;
// Severity defaults to error when empty.
type Error struct {
	Type     ErrorType
	Tag      ErrorTag
	Severity ErrorSeverity
	Path     string
	Message  string
	AppTag   string
	Info     map[string]string
	// Err is an optional wrapped cause, not serialized on the wire.
	Err error
}

// NewError returns an error with severity error.
func NewError(typ ErrorType, tag ErrorTag, msg string) *Error {
	return &Error{Type: typ, Tag: tag, Severity: SeverityError, Message: msg}
}

// WithPath returns a copy of e with Path set to p.
func (e *Error) WithPath(p string) *Error {
	c := *e
	c.Path = p
	return &c
}

// WithAppTag returns a copy of e with AppTag set to tag.
func (e *Error) WithAppTag(tag string) *Error {
	c := *e
	c.AppTag = tag
	return &c
}

// WithSeverity returns a copy of e with the severity set.
func (e *Error) WithSeverity(s ErrorSeverity) *Error {
	c := *e
	c.Severity = s
	return &c
}

// WithInfo returns a copy of e with one info key added.
func (e *Error) WithInfo(key, value string) *Error {
	c := *e
	c.Info = make(map[string]string, len(e.Info)+1)
	for k, v := range e.Info {
		c.Info[k] = v
	}
	c.Info[key] = value
	return &c
}

// WithCause returns a copy of e wrapping cause.
func (e *Error) WithCause(cause error) *Error {
	c := *e
	c.Err = cause
	return &c
}

// Error implements error.
func (e *Error) Error() string {
	tag := e.Tag
	if tag == "" {
		tag = "error"
	}
	if e.Message != "" {
		return fmt.Sprintf("%s: %s", tag, e.Message)
	}
	return string(tag)
}

// Unwrap returns the wrapped cause.
func (e *Error) Unwrap() error { return e.Err }

// AsError converts any error to *Error, preserving an existing *Error and
// mapping unknown errors to operation-failed application errors.
func AsError(err error) *Error {
	if err == nil {
		return nil
	}
	var me *Error
	if errors.As(err, &me) {
		return me
	}
	return &Error{
		Type:     ErrorTypeApplication,
		Tag:      TagOperationFailed,
		Severity: SeverityError,
		Message:  err.Error(),
		Err:      err,
	}
}

// HasTag reports whether err is or wraps a *Error with the given tag.
func HasTag(err error, tag ErrorTag) bool {
	var me *Error
	return errors.As(err, &me) && me.Tag == tag
}
