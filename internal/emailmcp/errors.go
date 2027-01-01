package emailmcp

import "fmt"

// toolError is an expected tool failure returned to the model with isError=true.
type toolError struct {
	message string
}

func (e *toolError) Error() string { return e.message }

func toolErrorf(format string, args ...any) error {
	return &toolError{message: fmt.Sprintf(format, args...)}
}

// invalidParamsError is reported as a JSON-RPC invalid params error, matching
// the previous implementation for malformed tool arguments.
type invalidParamsError struct {
	message string
}

func (e *invalidParamsError) Error() string { return e.message }

func invalidParamsf(format string, args ...any) error {
	return &invalidParamsError{message: fmt.Sprintf(format, args...)}
}
