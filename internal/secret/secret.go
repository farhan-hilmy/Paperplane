// Package secret holds credentials in a type that refuses to print itself,
// so a token cannot end up in a log line, error message or JSON by accident.
package secret

import "log/slog"

const redacted = "[REDACTED]"

type String struct{ v string }

func New(v string) String { return String{v: v} }

// Reveal returns the real value. Call it only where the value is sent to
// the platform it belongs to (an Authorization header).
func (s String) Reveal() string { return s.v }

func (s String) IsZero() bool { return s.v == "" }

func (s String) String() string               { return redacted }
func (s String) GoString() string             { return redacted }
func (s String) LogValue() slog.Value         { return slog.StringValue(redacted) }
func (s String) MarshalJSON() ([]byte, error) { return []byte(`"` + redacted + `"`), nil }
func (s String) MarshalText() ([]byte, error) { return []byte(redacted), nil }
