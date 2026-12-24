// cwdcontext_test.go exercises the context-carried cwd seam:
// a context seeded via WithCwd hands its value back through CwdFrom,
// a bare context falls back to Getwd,
// and WithCwd panics on an empty or relative dir.

package lymcwd

import (
	"context"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestWithCwd_RoundTrip(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const want = "/abs/path/to/worktree"
	ctx := WithCwd(context.Background(), want)

	got, err := CwdFrom(ctx)
	if err != nil {
		t.Fatalf("CwdFrom() error = %v; want nil", err)
	}
	if got != want {
		t.Errorf("CwdFrom() = %q; want %q", got, want)
	}
}

func TestCwdFrom_FallsBackToGetwd(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	want, wantErr := Getwd()

	got, err := CwdFrom(context.Background())
	if wantErr != nil {
		if err == nil {
			t.Fatalf("CwdFrom() error = nil; want an error matching Getwd()'s %v", wantErr)
		}
		return
	}
	if err != nil {
		t.Fatalf("CwdFrom() error = %v; want nil", err)
	}
	if got != want {
		t.Errorf("CwdFrom() = %q; want %q", got, want)
	}
}

func TestWithCwd_PanicsOnEmpty(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	defer func() {
		if recover() == nil {
			t.Error("WithCwd(ctx, \"\") did not panic; want a panic")
		}
	}()
	WithCwd(context.Background(), "")
}

func TestWithCwd_PanicsOnRelative(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	defer func() {
		if recover() == nil {
			t.Error("WithCwd(ctx, \"relative/x\") did not panic; want a panic")
		}
	}()
	WithCwd(context.Background(), "relative/x")
}
