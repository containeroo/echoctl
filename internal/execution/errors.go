package execution

import "fmt"

// ExitError represents an unsuccessful monitored command.
type ExitError struct {
	// Code is the shell-compatible process exit status.
	Code int

	// Cause is the underlying startup or cancellation error, if any.
	Cause error
}

// Error describes the failure without including captured command output.
func (e *ExitError) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("start command: %v", e.Cause)
	}

	return fmt.Sprintf("command exited with status %d", e.Code)
}

// Unwrap returns the underlying execution error.
func (e *ExitError) Unwrap() error {
	return e.Cause
}
