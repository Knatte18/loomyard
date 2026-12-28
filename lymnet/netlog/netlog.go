// Package netlog is the one way the network module writes log lines.
// It writes nothing itself: a program hands in a Sink, and until it does the lines go nowhere.
//
// Lines about a process start and end are not carried here.
package netlog

import (
	"io"
	"sync/atomic"
)

// Sink holds the functions that receive the module's log lines.
// The args of Debug, Info and Warn are alternating keys and values.
// SetOutput redirects the writer of the program's later lines.
// ShowInfo lets that writer get lines at info level too, and leaves a lower threshold as it is.
// A nil function drops its calls.
type Sink struct {
	Debug     func(msg string, args ...any)
	Info      func(msg string, args ...any)
	Warn      func(msg string, args ...any)
	SetOutput func(io.Writer)
	ShowInfo  func()
}

// current holds the sink the lines go to, nil until Set is called.
var current atomic.Pointer[Sink]

// Set hands in the sink that receives every later call.
func Set(sink Sink) {
	current.Store(&sink)
}

// Debug logs msg at debug level with the given key/value args.
func Debug(msg string, args ...any) {
	if sink := current.Load(); sink != nil && sink.Debug != nil {
		sink.Debug(msg, args...)
	}
}

// Info logs msg at info level with the given key/value args.
func Info(msg string, args ...any) {
	if sink := current.Load(); sink != nil && sink.Info != nil {
		sink.Info(msg, args...)
	}
}

// Warn logs msg at warn level with the given key/value args.
func Warn(msg string, args ...any) {
	if sink := current.Load(); sink != nil && sink.Warn != nil {
		sink.Warn(msg, args...)
	}
}

// SetOutput sends the program's later log lines to w.
func SetOutput(w io.Writer) {
	if sink := current.Load(); sink != nil && sink.SetOutput != nil {
		sink.SetOutput(w)
	}
}

// ShowInfo writes the program's later log lines at info level and above to its output, and debug lines as before.
func ShowInfo() {
	if sink := current.Load(); sink != nil && sink.ShowInfo != nil {
		sink.ShowInfo()
	}
}
