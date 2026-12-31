package errors

import (
	"errors"
	"fmt"
)

// Error codes
const (
	CodeNotFound       = "NOT_FOUND"
	CodeUnauthorized   = "UNAUTHORIZED"
	CodeForbidden      = "FORBIDDEN"
	CodeBadRequest     = "BAD_REQUEST"
	CodeConflict       = "CONFLICT"
	CodeInternal       = "INTERNAL"
	CodeUnavailable    = "UNAVAILABLE"
	CodeValidation     = "VALIDATION"
	CodeRateLimited    = "RATE_LIMITED"
	CodeNotImplemented = "NOT_IMPLEMENTED"
	// CodeQuotaExceeded refuses an upload that would pass a storage quota.
	// Its Details carry usedBytes, quotaBytes and scope.
	CodeQuotaExceeded = "QUOTA_EXCEEDED"
	// CodeFileMismatch refuses a file shown in place whose bytes are not what
	// its name says: a ".png" that is not a PNG. Its Details carry filename.
	CodeFileMismatch = "FILE_MISMATCH"
	// CodeInfected refuses a file or a message the virus scanner found a
	// virus in (422). Its Details carry filename and signature.
	CodeInfected = "INFECTED"
	// CodeScannerUnavailable refuses a file or a message whose check for
	// viruses could not be made just now (503): the scanner, or the storage
	// it reads a file from, did not answer, and the same request can be made
	// again. Its sentence is meant for the person, so it is sent as it is
	// although the status is a server's.
	CodeScannerUnavailable = "SCANNER_UNAVAILABLE"
)

var (
	ErrNotFound       = New(CodeNotFound, "resource not found")
	ErrUnauthorized   = New(CodeUnauthorized, "unauthorized")
	ErrForbidden      = New(CodeForbidden, "forbidden")
	ErrBadRequest     = New(CodeBadRequest, "bad request")
	ErrConflict       = New(CodeConflict, "resource already exists")
	ErrInternal       = New(CodeInternal, "internal server error")
	ErrUnavailable    = New(CodeUnavailable, "service unavailable")
	ErrValidation     = New(CodeValidation, "validation failed")
	ErrRateLimited    = New(CodeRateLimited, "rate limited")
	ErrNotImplemented = New(CodeNotImplemented, "not implemented")
)

type AppError struct {
	Code    string
	Message string
	Details map[string]any
	// Fields holds a sentence per request field, keyed by its JSON name, for
	// errors a person can fix. It is only ever sent with a client error.
	Fields map[string]string
	Cause  error
}

func (e *AppError) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("%s: %s (caused by: %v)", e.Code, e.Message, e.Cause)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func (e *AppError) Unwrap() error {
	return e.Cause
}

func New(code, message string) *AppError {
	return &AppError{Code: code, Message: message}
}

func Wrap(err error, code, message string) *AppError {
	return &AppError{Code: code, Message: message, Cause: err}
}

func IsCode(err error, code string) bool {
	var appErr *AppError
	if errors.As(err, &appErr) {
		return appErr.Code == code
	}
	return false
}

func GetCode(err error) string {
	var appErr *AppError
	if errors.As(err, &appErr) {
		return appErr.Code
	}
	return CodeInternal
}

func GetMessage(err error) string {
	var appErr *AppError
	if errors.As(err, &appErr) {
		return appErr.Message
	}
	return err.Error()
}

func GetDetails(err error) map[string]any {
	var appErr *AppError
	if errors.As(err, &appErr) {
		return appErr.Details
	}
	return nil
}

// FieldsSummary is what a client that ignores the fields is told when more
// than one field is wrong.
const FieldsSummary = "Some fields need attention."

// Field is an error about one field of a request, keyed by its JSON name.
// Its message is that field's sentence.
func Field(code, field, message string) *AppError {
	return &AppError{Code: code, Message: message, Fields: map[string]string{field: message}}
}

// Fields is an error about several fields of a request, keyed by their JSON
// names. With one field the message is that field's sentence, with more it is
// FieldsSummary, so a client that does not read the fields still shows something true.
func Fields(code string, fields map[string]string) *AppError {
	e := &AppError{Code: code, Message: FieldsSummary, Fields: fields}
	if len(fields) == 1 {
		for _, m := range fields {
			e.Message = m
		}
	}
	return e
}

// GetFields returns the per-field sentences of err, or nil.
func GetFields(err error) map[string]string {
	var appErr *AppError
	if errors.As(err, &appErr) {
		return appErr.Fields
	}
	return nil
}
