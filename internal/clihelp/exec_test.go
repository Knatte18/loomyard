// exec_test.go tests the exit-state holder, the Execute seam adapter, and WrapRun.
// Tests use synthetic cobra command trees built in-test.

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

// handlerReturning returns a handler function that writes nothing and returns the given exit code.
func handlerReturning(code int) func(io.Writer, []string) int {
	return func(_ io.Writer, _ []string) int { return code }
}

// TestExecute_NilArgsIgnoresProcessArgs is not parallel, since it replaces os.Args.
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

	if !strings.Contains(buf.String(), "unknown command") {
		t.Errorf("Execute(bogus) output = %q; want to contain \"unknown command\"", buf.String())
	}

	var env map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(buf.String())), &env); err != nil {
		t.Errorf("Execute(bogus) output is not valid JSON: %v; output: %q", err, buf.String())
	} else if ok, _ := env["ok"].(bool); ok {
		t.Errorf("Execute(bogus) envelope ok = true; want false")
	}
}

func TestExecute_AbortedPreRunSkipsEveryRunEButAGroups(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name     string
		args     []string
		wantHelp bool
	}{
		{"Leaf", []string{"group", "leaf"}, false},
		{"Group", []string{"group"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ran := false

			root := &cobra.Command{
				Use:   "root",
				Short: "test root",
				PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
					Abort(cmd.Context(), 2)
					return nil
				},
			}
			group := &cobra.Command{Use: "group", Short: "test group", RunE: GroupRunE}
			group.AddCommand(&cobra.Command{Use: "leaf", RunE: func(*cobra.Command, []string) error {
				ran = true
				return nil
			}})
			root.AddCommand(group)

			var buf bytes.Buffer
			code := Execute(root, &buf, tt.args)

			if ran {
				t.Errorf("Execute(%q) ran the leaf's RunE after Abort; want it skipped", tt.args)
			}
			if code != 2 {
				t.Errorf("Execute(%q) after Abort = %d; want 2", tt.args, code)
			}
			if gotHelp := strings.Contains(buf.String(), "test group"); gotHelp != tt.wantHelp {
				t.Errorf("Execute(%q) after Abort printed %q; want the group's help: %v", tt.args, buf.String(), tt.wantHelp)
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
