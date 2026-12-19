// exec_test.go tests the exit-state holder, the Execute seam adapter, and WrapRun.
// Tests use synthetic cobra command trees built in-test — no real lym commands.

package clihelp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// handlerReturning returns a WrapRun-compatible handler function that writes
// nothing and returns the given exit code.
func handlerReturning(code int) func(io.Writer, []string) int {
	return func(_ io.Writer, _ []string) int { return code }
}

// TestExecute_NilArgsIgnoresProcessArgs verifies that Execute and ExecuteIn given nil args run the command with none.
// It is not parallel, since it replaces os.Args.
func TestExecute_NilArgsIgnoresProcessArgs(t *testing.T) {
	tiergate.Require(t, 0)

	processArgs := os.Args
	t.Cleanup(func() { os.Args = processArgs })
	os.Args = []string{processArgs[0], "--no-such-flag"}

	tests := []struct {
		name    string
		execute func(*cobra.Command, io.Writer) int
	}{
		{"Execute", func(root *cobra.Command, out io.Writer) int { return Execute(root, out, nil) }},
		{"ExecuteIn", func(root *cobra.Command, out io.Writer) int { return ExecuteIn(root, t.TempDir(), out, nil) }},
	}
	for _, tt := range tests {
		var got []string
		root := &cobra.Command{Use: "root", RunE: func(_ *cobra.Command, args []string) error {
			got = args
			return nil
		}}

		var buf bytes.Buffer
		if code := tt.execute(root, &buf); code != 0 || len(got) != 0 {
			t.Errorf("%s(nil) = %d with args %q and output %q; want 0 with no args", tt.name, code, got, buf.String())
		}
	}
}

// TestExecute_HandlerExitCode verifies that Execute returns the exit code of a WrapRun handler.
func TestExecute_HandlerExitCode(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		code int
	}{
		{"ok", 0},
		{"fail", 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			root := &cobra.Command{Use: "root", Short: "test root"}
			root.AddCommand(&cobra.Command{
				Use:  tt.name,
				RunE: WrapRun(handlerReturning(tt.code)),
			})

			var buf bytes.Buffer
			got := Execute(root, &buf, []string{tt.name})
			if got != tt.code {
				t.Errorf("Execute(%s) = %d; want %d", tt.name, got, tt.code)
			}
		})
	}
}

func TestExecute_UnknownSubcommandReturnsOneAndWritesUnknownCommand(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	root := &cobra.Command{Use: "root", Short: "test root"}
	root.AddCommand(&cobra.Command{Use: "known", Short: "known sub"})

	var buf bytes.Buffer
	got := Execute(root, &buf, []string{"bogus"})
	if got != 1 {
		t.Errorf("Execute(bogus) = %d; want 1", got)
	}

	// The cobra error message must appear, embedded in the JSON value.
	if !strings.Contains(buf.String(), "unknown command") {
		t.Errorf("Execute(bogus) output = %q; want to contain \"unknown command\"", buf.String())
	}

	// The output must be a well-formed JSON envelope with ok=false.
	var env map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(buf.String())), &env); err != nil {
		t.Errorf("Execute(bogus) output is not valid JSON: %v; output: %q", err, buf.String())
	} else if ok, _ := env["ok"].(bool); ok {
		t.Errorf("Execute(bogus) envelope ok = true; want false")
	}
}

// TestWrap_ShortCircuitsAfterAbort verifies the abort path of WrapRun and WrapRunCtx handlers.
// When Abort is called on the command's context before the leaf fires, the handler short-circuits without running.
// Execute then reports the aborted code.
func TestWrap_ShortCircuitsAfterAbort(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		wrap func(ran *bool) func(*cobra.Command, []string) error
	}{
		{"WrapRun", func(ran *bool) func(*cobra.Command, []string) error {
			return WrapRun(func(_ io.Writer, _ []string) int { *ran = true; return 0 })
		}},
		{"WrapRunCtx", func(ran *bool) func(*cobra.Command, []string) error {
			return WrapRunCtx(func(_ context.Context, _ io.Writer, _ []string) int { *ran = true; return 0 })
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Track whether the leaf RunE body ran.
			ran := false

			root := &cobra.Command{
				Use:   "root",
				Short: "test root",
				// PersistentPreRunE signals abort before any leaf RunE fires.
				PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
					Abort(cmd.Context(), 2)
					return nil
				},
			}
			root.AddCommand(&cobra.Command{Use: "leaf", RunE: tt.wrap(&ran)})

			var buf bytes.Buffer
			code := Execute(root, &buf, []string{"leaf"})

			if ran {
				t.Errorf("%s: leaf body ran after Abort; want short-circuit", tt.name)
			}
			if code != 2 {
				t.Errorf("Execute after Abort = %d; want 2", code)
			}
		})
	}
}

func TestExecute_ConcurrentInvocationsDoNotCrossExitCodes(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// Run two concurrent Execute calls, one returning 0 and one returning 7.
	// Each must report its own code.
	// This guards the per-invocation holder invariant:
	// if exitState were a package-level variable the codes would race and at least one assertion would flake.
	const iterations = 50

	var wg sync.WaitGroup
	wg.Add(2 * iterations)

	for i := 0; i < iterations; i++ {
		// Success invocation: always expects 0.
		go func() {
			defer wg.Done()
			root := &cobra.Command{Use: "root"}
			root.AddCommand(&cobra.Command{
				Use:  "sub",
				RunE: WrapRun(handlerReturning(0)),
			})
			var buf bytes.Buffer
			if code := Execute(root, &buf, []string{"sub"}); code != 0 {
				t.Errorf("concurrent success invocation = %d; want 0", code)
			}
		}()

		// Failure invocation: always expects 7.
		go func() {
			defer wg.Done()
			root := &cobra.Command{Use: "root"}
			root.AddCommand(&cobra.Command{
				Use:  "sub",
				RunE: WrapRun(handlerReturning(7)),
			})
			var buf bytes.Buffer
			if code := Execute(root, &buf, []string{"sub"}); code != 7 {
				t.Errorf("concurrent failure invocation = %d; want 7", code)
			}
		}()
	}

	wg.Wait()
}

// TestExecuteIn_HandlerObservesInjectedCwd verifies that the handler sees the exact directory passed to ExecuteIn.
// It reads the directory through lymcwd.CwdFrom(cmd.Context()).
func TestExecuteIn_HandlerObservesInjectedCwd(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const want = "/injected/cwd"
	var got string

	root := &cobra.Command{Use: "root", Short: "test root"}
	root.AddCommand(&cobra.Command{
		Use: "where",
		RunE: WrapRunCtx(func(ctx context.Context, _ io.Writer, _ []string) int {
			cwd, err := lymcwd.CwdFrom(ctx)
			if err != nil {
				t.Fatalf("lymcwd.CwdFrom() error = %v; want nil", err)
			}
			got = cwd
			return 0
		}),
	})

	var buf bytes.Buffer
	if code := ExecuteIn(root, want, &buf, []string{"where"}); code != 0 {
		t.Errorf("ExecuteIn(where) = %d; want 0", code)
	}
	if got != want {
		t.Errorf("lymcwd.CwdFrom(cmd.Context()) = %q; want %q", got, want)
	}
}

// TestExecute_HandlerObservesProcessCwd verifies that a handler run through Execute observes the process cwd.
func TestExecute_HandlerObservesProcessCwd(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	want, err := lymcwd.Getwd()
	if err != nil {
		t.Fatalf("lymcwd.Getwd() error = %v; want nil", err)
	}
	var got string

	root := &cobra.Command{Use: "root", Short: "test root"}
	root.AddCommand(&cobra.Command{
		Use: "where",
		RunE: WrapRunCtx(func(ctx context.Context, _ io.Writer, _ []string) int {
			cwd, cwdErr := lymcwd.CwdFrom(ctx)
			if cwdErr != nil {
				t.Fatalf("lymcwd.CwdFrom() error = %v; want nil", cwdErr)
			}
			got = cwd
			return 0
		}),
	})

	var buf bytes.Buffer
	if code := Execute(root, &buf, []string{"where"}); code != 0 {
		t.Errorf("Execute(where) = %d; want 0", code)
	}
	if got != want {
		t.Errorf("lymcwd.CwdFrom(cmd.Context()) via Execute = %q; want process cwd %q", got, want)
	}
}

// TestRunRootCtx_PropagatesContextValue verifies that RunRootCtx carries a context value into the command's context.
func TestRunRootCtx_PropagatesContextValue(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const want = "/propagated/cwd"
	var got string

	root := &cobra.Command{Use: "root", Short: "test root"}
	root.AddCommand(&cobra.Command{
		Use: "leaf",
		RunE: WrapRunCtx(func(ctx context.Context, _ io.Writer, _ []string) int {
			cwd, err := lymcwd.CwdFrom(ctx)
			if err != nil {
				t.Fatalf("lymcwd.CwdFrom() error = %v; want nil", err)
			}
			got = cwd
			return 0
		}),
	})
	root.SetArgs([]string{"leaf"})

	var buf bytes.Buffer
	root.SetOut(&buf)
	root.SetErr(&buf)

	ctx := lymcwd.WithCwd(context.Background(), want)
	if code := RunRootCtx(ctx, root, &buf); code != 0 {
		t.Errorf("RunRootCtx() = %d; want 0", code)
	}
	if got != want {
		t.Errorf("propagated cwd = %q; want %q", got, want)
	}
}

// TestWrapRunCtx_ReceivesCommandContext verifies that a WrapRunCtx-wrapped handler receives the command's own context.
// The test seeds a value into that context and observes it in the handler.
func TestWrapRunCtx_ReceivesCommandContext(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const want = "/seeded/cwd"
	var got string

	root := &cobra.Command{Use: "root", Short: "test root"}
	root.AddCommand(&cobra.Command{
		Use: "leaf",
		RunE: WrapRunCtx(func(ctx context.Context, _ io.Writer, _ []string) int {
			cwd, err := lymcwd.CwdFrom(ctx)
			if err != nil {
				t.Fatalf("lymcwd.CwdFrom() error = %v; want nil", err)
			}
			got = cwd
			return 0
		}),
	})

	var buf bytes.Buffer
	if code := ExecuteIn(root, want, &buf, []string{"leaf"}); code != 0 {
		t.Errorf("ExecuteIn(leaf) = %d; want 0", code)
	}
	if got != want {
		t.Errorf("WrapRunCtx handler observed cwd = %q; want %q", got, want)
	}
}
