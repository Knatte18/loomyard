// Package gopanic starts goroutines whose panic goes to a catcher the goroutine's context carries.
// A process that runs several pieces of work, as a dobby runs its batten passes, puts a catcher on each piece's context.
// A panic of any goroutine of that piece then ends that piece alone and leaves the process running.
// A goroutine whose context carries no catcher panics again with the recovered value,
// so a process that runs one piece of work crashes as it does on any unrecovered panic.
// Group is for work that carries no context: it raises a goroutine's panic on the goroutine that waits for it.
//
// Leaf rule: production code imports the standard library only.
// leaf_enforcement_test.go enforces it.
package gopanic

import (
	"context"
	"fmt"
	"runtime/debug"
	"sync"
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

// Group runs goroutines and waits for them.
// It raises a panic of one on the waiting goroutine, so whatever recovers a panic of the waiter covers them all.
// The zero Group is ready to use.
type Group struct {
	running sync.WaitGroup

	// mu guards panicked.
	mu sync.Mutex
	// panicked is the text of a panic no Wait has raised yet, empty for none.
	panicked string
}

// Go runs fn on a new goroutine of the group and keeps a panic of fn for Wait.
func (g *Group) Go(fn func()) {
	g.running.Add(1)
	go func() {
		defer g.running.Done()
		defer func() {
			if recovered := recover(); recovered != nil {
				g.mu.Lock()
				defer g.mu.Unlock()
				g.panicked = fmt.Sprintf("%v\n\nthe goroutine that panicked:\n%s", recovered, debug.Stack())
			}
		}()
		fn()
	}()
}

// Wait returns once every goroutine of the group ended.
// When one of them panicked, it panics with that goroutine's panic value and stack as text, once for the panic.
func (g *Group) Wait() {
	g.running.Wait()
	g.mu.Lock()
	panicked := g.panicked
	g.panicked = ""
	g.mu.Unlock()
	if panicked != "" {
		panic(panicked)
	}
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
