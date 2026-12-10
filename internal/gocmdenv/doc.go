// Package gocmdenv pins the environment of a go command lym runs on a module it does not own,
// so the module's own files choose neither the Go release that runs nor a rewrite of its go.mod or go.sum.
//
// The default `GOTOOLCHAIN=auto` lets a go.mod's `go` or `toolchain` line choose the release that runs.
// A line naming a release above the running one makes go download that release and run it in its own place.
// Local sets `GOTOOLCHAIN=local`, which keeps the go command that was started.
// LocalReadOnly also appends `-mod=readonly` to GOFLAGS,
// so a go command that would change go.mod or go.sum fails instead of writing either.
// Both take a whole environment, nil standing for the process's own, as exec.Cmd's Env does.
//
// It imports the standard library only.
package gocmdenv
