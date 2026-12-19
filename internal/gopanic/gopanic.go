// Package gopanic starts goroutines whose panic goes to a catcher the goroutine's context carries.
// A process that runs several pieces of work, as a dobby runs its batten passes, puts a catcher on each piece's context.
// A panic of any goroutine of that piece then ends that piece alone and leaves the process running.
// A goroutine whose context carries no catcher panics again with the recovered value,
// so a process that runs one piece of work crashes as it does on any unrecovered panic.
//
// Leaf rule: production code imports the standard library only.
// leaf_enforcement_test.go enforces it.
package gopanic

import (
	"context"
	"runtime/debug"
)

// Catcher receives the value a goroutine panicked with and that goroutine's stack.
// Several goroutines may call it at once.
type Catcher func(recovered any, stack []byte)

// catcherKey is the context key the catcher is carried under.
type catcherKey struct{}

// WithCatcher returns a copy of ctx that carries catch, so a goroutine Go starts under it hands its panic to catch.
func WithCatcher(ctx context.Context, catch Catcher) context.Context {
	return context.WithValue(ctx, catcherKey{}, catch)
}

// Go runs fn on a new goroutine and recovers a panic of fn.
// The recovered value and the goroutine's stack go to the catcher ctx carries.
// With no catcher on ctx, the goroutine panics again with the value.
func Go(ctx context.Context, fn func()) {
	go func() {
		defer func() {
			recovered := recover()
			if recovered == nil {
				return
			}
			catch, ok := ctx.Value(catcherKey{}).(Catcher)
			if !ok {
				panic(recovered)
			}
			catch(recovered, debug.Stack())
		}()
		fn()
	}()
}
