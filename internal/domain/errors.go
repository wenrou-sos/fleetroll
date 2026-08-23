package domain

import (
	"errors"
	"fmt"
)

type ErrorKind string

const (
	ErrorValidation ErrorKind = "validation"
	ErrorNotFound   ErrorKind = "not_found"
	ErrorConflict   ErrorKind = "conflict"
	ErrorState      ErrorKind = "invalid_state"
	ErrorInternal   ErrorKind = "internal"
)

type Error struct {
	Kind    ErrorKind
	Code    string
	Message string
	Fields  map[string]string
	Cause   error
}

func (e *Error) Error() string {
	if e.Cause == nil {
		return e.Message
	}
	return fmt.Sprintf("%s: %v", e.Message, e.Cause)
}

func (e *Error) Unwrap() error { return e.Cause }

func Validation(code, message string, fields map[string]string) error {
	return &Error{Kind: ErrorValidation, Code: code, Message: message, Fields: fields}
}

func NotFound(entity, id string) error {
	return &Error{
		Kind:    ErrorNotFound,
		Code:    entity + "_not_found",
		Message: fmt.Sprintf("%s %q was not found", entity, id),
	}
}

func Conflict(code, message string) error {
	return &Error{Kind: ErrorConflict, Code: code, Message: message}
}

func InvalidState(code, message string) error {
	return &Error{Kind: ErrorState, Code: code, Message: message}
}

func Internal(message string, cause error) error {
	return &Error{Kind: ErrorInternal, Code: "internal_error", Message: message, Cause: cause}
}

func AsError(err error) (*Error, bool) {
	var target *Error
	return target, errors.As(err, &target)
}

func IsNotFound(err error) bool {
	value, ok := AsError(err)
	return ok && value.Kind == ErrorNotFound
}
