package commands

import "fmt"

// InvalidInputError marks a request the caller got wrong. Unlike a failed send it must reach the
// caller as a failure, never as a success, and says nothing about the connection to the vehicle:
// the BLE queue keeps the connection open for the commands queued behind it. The message is
// "invalid request body: <detail>" (see ErrInvalidBody); errors.Is(err, ErrInvalidBody) matches.
// Type and name of wimaha 2.5.0; the registry of the superdcat fork produces it (invalidBodyf).
type InvalidInputError struct{ msg string }

func (e *InvalidInputError) Error() string { return e.msg }

// Is reports that every InvalidInputError is an ErrInvalidBody.
func (e *InvalidInputError) Is(target error) bool { return target == ErrInvalidBody }

func invalidInput(format string, args ...interface{}) error {
	return &InvalidInputError{msg: fmt.Sprintf(format, args...)}
}

// NotRetriedError marks a send that failed and is deliberately not retried, because repeating it
// is not safe (the rear trunk is a toggle: the car may have acted before the reply was lost).
// Like every non-retried error it is reported to the API caller, so a failed toggle does not
// come back as result=true. The connection is still closed as after any failed send.
// Type and name of wimaha 2.5.0; the registry wraps the vehicle error in it (notRetried).
type NotRetriedError struct {
	msg   string
	cause error
}

func (e *NotRetriedError) Error() string { return e.msg }

// Unwrap returns the vehicle error, when there is one.
func (e *NotRetriedError) Unwrap() error { return e.cause }

func notRetried(format string, args ...interface{}) error {
	return &NotRetriedError{msg: fmt.Sprintf(format, args...)}
}
