// cwdcontext.go carries an explicit working directory through a context.Context,
// so that callees need not read the process working directory.

package lymcwd

import (
	"context"
	"fmt"
	"path/filepath"
)

// cwdKey is the context key type of the injected cwd.
// No key of another package collides with it, not even one with the same string key.
type cwdKey struct{}

// WithCwd returns a copy of ctx that carries dir, an absolute path, as its injected working directory.
// It does not normalize dir with filepath.Abs.
func WithCwd(ctx context.Context, dir string) context.Context {
	if dir == "" {
		panic(fmt.Sprintf("lymcwd.WithCwd: dir must be an absolute path, got %q", dir))
	}
	if !filepath.IsAbs(dir) {
		panic(fmt.Sprintf("lymcwd.WithCwd: dir must be an absolute path, got %q", dir))
	}
	return context.WithValue(ctx, cwdKey{}, dir)
}

// CwdFrom returns the cwd injected into ctx, or else the result of Getwd.
func CwdFrom(ctx context.Context) (string, error) {
	if dir, ok := ctx.Value(cwdKey{}).(string); ok {
		return dir, nil
	}
	return Getwd()
}
