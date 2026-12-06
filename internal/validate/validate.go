// Package validate collects every problem with an input at once, so users
// fix them all in one pass instead of one error per attempt.
package validate

import (
	"fmt"
	"strings"
)

// FieldError is one invalid field.
type FieldError struct {
	// Field is the JSON path of the field, such as spec.commands[1].run.
	Field string
	// Message says what is wrong and how to fix it.
	Message string
	// Line is the 1-based line in the YAML source, when known.
	Line int
}

// Errors is a validation failure listing every invalid field.
type Errors struct {
	Fields []FieldError
}

func (e *Errors) Error() string {
	parts := make([]string, 0, len(e.Fields))
	for _, f := range e.Fields {
		s := f.Field + ": " + f.Message
		if f.Line > 0 {
			s = fmt.Sprintf("line %d: %s", f.Line, s)
		}
		parts = append(parts, s)
	}
	return "invalid input: " + strings.Join(parts, "; ")
}

// Add records a problem with field.
func (e *Errors) Add(field, format string, args ...any) {
	e.Fields = append(e.Fields, FieldError{Field: field, Message: fmt.Sprintf(format, args...)})
}

// Err returns e if it has any problems, and nil otherwise.
func (e *Errors) Err() error {
	if e == nil || len(e.Fields) == 0 {
		return nil
	}
	return e
}
