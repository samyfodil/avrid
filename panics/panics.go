// Package panics turns a panic on one of avrid's goroutines into an error
// for the goroutine that drives the page, as a panic left there ends the
// process.
package panics

import (
	"fmt"
	"runtime/debug"
)

// An Error is a panic recovered on one of avrid's goroutines: what it
// panicked with, and its stack then.
type Error struct {
	Value any
	Stack []byte
}

func (e *Error) Error() string { return fmt.Sprintf("panic: %v\n\n%s", e.Value, e.Stack) }

// Unwrap is what the goroutine panicked with, if an error.
func (e *Error) Unwrap() error {
	err, _ := e.Value.(error)
	return err
}

// Of is p, what a goroutine panicked with, as an Error with its stack, or
// nil if p is.
func Of(p any) error {
	if p == nil {
		return nil
	}
	if e, ok := p.(*Error); ok {
		return e
	}
	return &Error{Value: p, Stack: debug.Stack()}
}

// Catch, deferred, sets *err to what the goroutine panics with, if it
// does.
func Catch(err *error) {
	if p := recover(); p != nil {
		*err = Of(p)
	}
}

// Try calls fn, giving what it panics with as its error, if it does.
func Try(fn func() error) (err error) {
	defer Catch(&err)
	return fn()
}

// Go runs fn on a goroutine of its own, on which a fault at a bad address
// panics rather than ends the process, giving failed what fn panics with,
// if it does.
func Go(fn func(), failed func(error)) {
	go func() {
		debug.SetPanicOnFault(true)
		defer func() {
			if p := recover(); p != nil {
				failed(Of(p))
			}
		}()
		fn()
	}()
}
