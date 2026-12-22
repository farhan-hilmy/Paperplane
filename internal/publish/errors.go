package publish

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

var (
	// ErrUnauthorized means the platform rejected the access token
	// (missing, wrong, expired, or lacking the needed scopes).
	ErrUnauthorized = errors.New("the repository rejected the access token")
	// ErrNotFound means the draft or record does not exist (or is not yours).
	ErrNotFound = errors.New("the draft or record was not found")
	// ErrFileTooLarge means the upload exceeded the configured size limit.
	ErrFileTooLarge = errors.New("the file is too large")
)

// ValidationError lists form fields that are missing or invalid, keyed by
// form field name.
type ValidationError struct {
	Fields map[string]string
}

func (e *ValidationError) Error() string {
	keys := make([]string, 0, len(e.Fields))
	for k := range e.Fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = k + ": " + e.Fields[k]
	}
	return "invalid fields: " + strings.Join(parts, "; ")
}

// APIError is an error response from a platform's API.
type APIError struct {
	Platform    string
	Op          string // what we were doing, e.g. "create draft"
	Status      int
	Message     string
	FieldErrors []FieldError
}

type FieldError struct {
	Field   string
	Message string
}

func (e *APIError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %s failed (HTTP %d)", e.Platform, e.Op, e.Status)
	if e.Message != "" {
		b.WriteString(": ")
		b.WriteString(e.Message)
	}
	for _, f := range e.FieldErrors {
		fmt.Fprintf(&b, "; %s: %s", f.Field, f.Message)
	}
	return b.String()
}

// Is lets errors.Is(err, ErrUnauthorized) and errors.Is(err, ErrNotFound)
// match API errors by status code.
func (e *APIError) Is(target error) bool {
	switch target {
	case ErrUnauthorized:
		return e.Status == 401 || e.Status == 403
	case ErrNotFound:
		return e.Status == 404 || e.Status == 410
	case ErrFileTooLarge:
		return e.Status == 413
	}
	return false
}
