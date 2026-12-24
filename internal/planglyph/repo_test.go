// repo_test.go tests the exported query wrappers TOC, Glyphs, Resolve and Expand,
// and the classification of a query that runs git.
// It also declares writeFixtureRepo, the shared on-disk Go fixture builder.

package planglyph

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/quarry/quarry"
)

// writeFixtureRepo writes files, keyed by repository-relative path, under a fresh t.TempDir().
// It returns that directory's absolute path, which serves as the repository root.
func writeFixtureRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	return plankit.Repo(t, files)
}

func TestTOC_Success(t *testing.T) {
	tiergate.Require(t, 0)
	root := writeFixtureRepo(t, map[string]string{"sub/a.go": "package sub\n\nfunc Foo() {}\n"})

	answer, err := TOC(root, "sub")
	if err != nil {
		t.Fatalf("TOC(%q, %q) returned error: %v", root, "sub", err)
	}
	if answer.Dir != "sub" {
		t.Errorf("TOC(%q, %q).Dir = %q; want %q", root, "sub", answer.Dir, "sub")
	}
}

func TestTOC_QuarryUnavailable(t *testing.T) {
	tiergate.Require(t, 0)
	missing := filepath.Join(t.TempDir(), "does-not-exist")

	_, err := TOC(missing, "sub")
	if !errors.Is(err, ErrQuarryUnavailable) {
		t.Errorf("TOC(%q, ...) error = %v; want errors.Is(err, ErrQuarryUnavailable)", missing, err)
	}
}

func TestGlyphs_Success(t *testing.T) {
	tiergate.Require(t, 0)
	root := writeFixtureRepo(t, map[string]string{"sub/a.go": "package sub\n\nfunc Foo() {}\n"})

	answer, err := Glyphs(root, "sub")
	if err != nil {
		t.Fatalf("Glyphs(%q, %q) returned error: %v", root, "sub", err)
	}
	if len(answer.Symbols) != 1 || answer.Symbols[0].ID != "sub#Foo" {
		t.Errorf("Glyphs(%q, %q).Symbols = %+v; want one symbol %q", root, "sub", answer.Symbols, "sub#Foo")
	}
}

func TestResolve_Success(t *testing.T) {
	tiergate.Require(t, 0)
	root := writeFixtureRepo(t, map[string]string{"sub/a.go": "package sub\n\nfunc Foo() {}\n"})

	results, err := Resolve(root, []string{"sub#Foo"})
	if err != nil {
		t.Fatalf("Resolve(%q, ...) returned error: %v", root, err)
	}
	if len(results) != 1 || results[0].Target != "sub#Foo" {
		t.Errorf("Resolve(%q, ...) = %+v; want one result for %q", root, results, "sub#Foo")
	}
}

func TestExpand_Success(t *testing.T) {
	tiergate.Require(t, 0)
	root := writeFixtureRepo(t, map[string]string{"sub/a.go": "package sub\n\ntype T struct{}\n"})

	answer, err := Expand(root, "sub#T")
	if err != nil {
		t.Fatalf("Expand(%q, %q) returned error: %v", root, "sub#T", err)
	}
	if answer.ID != "sub#T" {
		t.Errorf("Expand(%q, %q).ID = %q; want %q", root, "sub#T", answer.ID, "sub#T")
	}
}

// gitCallError stands for a git call that failed other than by git rejecting it.
type gitCallError struct{}

// Error implements error.
func (*gitCallError) Error() string { return "git did not start" }

func TestGitQueryError(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	gitFailure := &gitCallError{}
	quarryFailure := errors.New("no index")
	tests := []struct {
		name       string
		facts      gitQueryFacts
		want       string
		gitMatches bool
		quarryDown bool
	}{
		{
			name:       "a git failure outranks a successful answer",
			facts:      gitQueryFacts{GitFailure: gitFailure, Op: "delta a..b"},
			want:       "planglyph: delta a..b: git did not start",
			gitMatches: true,
		},
		{
			name:       "a git failure outranks a quarry error",
			facts:      gitQueryFacts{GitFailure: gitFailure, QuarryErr: quarryFailure, Op: `enclose at "HEAD"`},
			want:       `planglyph: enclose at "HEAD": git did not start`,
			gitMatches: true,
		},
		{
			name:       "a quarry error is unavailability",
			facts:      gitQueryFacts{QuarryErr: quarryFailure, Op: "delta a..b"},
			want:       ErrQuarryUnavailable.Error() + ": delta a..b: no index",
			quarryDown: true,
		},
		{
			name:       "an answer one result short is unavailability",
			facts:      gitQueryFacts{Op: `enclose at ""`, CountedAs: "enclose", Results: 1, Targets: 2},
			want:       ErrQuarryUnavailable.Error() + ": enclose returned 1 result(s) for 2 target(s)",
			quarryDown: true,
		},
		{
			name:  "no failure and a full answer is no error",
			facts: gitQueryFacts{Op: `enclose at ""`, CountedAs: "enclose", Results: 2, Targets: 2},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := gitQueryError(tt.facts)
			got := ""
			if err != nil {
				got = err.Error()
			}
			if got != tt.want {
				t.Errorf("gitQueryError(%+v) = %q; want %q", tt.facts, got, tt.want)
			}
			var asGit *gitCallError
			if errors.Is(err, gitFailure) != tt.gitMatches || errors.As(err, &asGit) != tt.gitMatches {
				t.Errorf("gitQueryError(%+v) = %v; want it to match the git failure: %t", tt.facts, err, tt.gitMatches)
			}
			if errors.Is(err, ErrQuarryUnavailable) != tt.quarryDown {
				t.Errorf("gitQueryError(%+v) = %v; want ErrQuarryUnavailable: %t", tt.facts, err, tt.quarryDown)
			}
		})
	}
}

func TestEnsureResolveCoverage(t *testing.T) {
	tiergate.Require(t, 0)
	targets := []string{"sub#A", "sub#B"}

	if err := ensureResolveCoverage(targets, make([]quarry.ResolveResult, 2)); err != nil {
		t.Errorf("ensureResolveCoverage() with a covering answer = %v; want nil", err)
	}

	err := ensureResolveCoverage(targets, make([]quarry.ResolveResult, 1))
	if err == nil {
		t.Fatalf("ensureResolveCoverage() with a short answer = nil; want a wrapped ErrQuarryUnavailable — the uncovered target would otherwise silently skip validation")
	}
	if !errors.Is(err, ErrQuarryUnavailable) {
		t.Errorf("ensureResolveCoverage() error = %v; want it to wrap ErrQuarryUnavailable", err)
	}
}
