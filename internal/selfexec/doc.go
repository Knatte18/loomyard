// doc.go carries the package-level doc comment for internal/selfexec.

// Package selfexec resolves and re-execs the running lym binary.
// Watcher lets a long-lived process replace itself when its binary has been replaced on disk.
// Every command lym builds for another process to run later must name its binary through LymBinary.
//
// LymBinary is the one lookup of "this lym binary".
// Under go test it refuses with ErrTestBinary instead of returning the test binary's path:
// a test binary handed a lym verb runs its whole suite,
// and a tmux job that suite pins runs it again in every session it starts, without end.
// ResolveLymBinary applies the same refusal to an injectable lookup, so a test's stand-in path still passes.
// For a lookup that only reads the binary, such as a build identity or a commit label, use os.Executable.
// A shell command that names a bare `lym` cannot carry the path, so EnvWithLymFirst puts the binary first on its PATH.
//
// A Watcher keeps the executable path that New or NewFor resolved.
// Never re-resolve it, because on Linux a replaced binary's /proc/self/exe names a deleted file.
// A changed identity is acted on only when it is seen on two consecutive checks,
// so a binary caught mid-write is not exec'd.
// Replaced answers by the same rule and execs nothing, for a process that ends itself on a replaced binary.
// RunsInstalled tells from one reading whether the installed binary is the one running, and execs nothing.
// After a failed exec, no later check execs for that identity again.
// Reexec execs the recorded path whether it changed or not, for a process that must end its own image.
// The new image keeps the process's children but none of the goroutines that waited on them,
// so a caller that starts children reaps them again with `proc.ReapInheritedChildren` before it starts one.
// Nothing a poll repeats logs above Debug.
//
// Two guards keep the helper from replacing the wrong process.
// Under go test an exec returns an error instead of replacing the process, so a test binary is never replaced.
// On Windows there is no exec: Check does nothing, CanReexec answers false and the process keeps running.
// Replaced and RunsInstalled answer there as on any platform,
// so a process that waits for its own re-exec asks CanReexec first.
//
// Call Check or CheckWith from the process's own poll;
// the package adds no wake of its own (PATTERN-daemon-wakeups).
//
// Leaf rule: production code imports the standard library and internal/logger only.
// leaf_enforcement_test.go enforces it.
// See PATTERN-leaf-packages.
package selfexec
