// lintfamily_integration_test.go holds the lint family's one broad test over plain git repositories, with no hub.
// It covers the lint-comments, lint-pattern, lint-tiers and lint-limits verbs,
// and the plan gate's headroom parity with validate-plan.

package loomcli

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/pattern"
	"github.com/Knatte18/loomyard/internal/planglyph"
	"github.com/Knatte18/loomyard/internal/shedrecipe"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// lintCommitAll stages every change under dir and commits it as message.
func lintCommitAll(t *testing.T, dir, message string) {
	t.Helper()
	gitkit.Git(t, dir, "add", "-A")
	gitkit.Git(t, dir, "commit", "-q", "-m", message)
}

// lintPatternOverviewOfSize returns a PATTERN.md of exactly total bytes: a heading, one filler line, then entry.
func lintPatternOverviewOfSize(total int, entry string) string {
	const heading = "# PATTERN\n"
	tail := entry + "\n"
	return heading + strings.Repeat("x", total-len(heading)-len("\n\n")-len(tail)) + "\n\n" + tail
}

// TestLintVerbs_OverPlainRepositories drives the lint verbs of the loom command over plain git repositories.
// Each step builds a repository of its own, so no step depends on another's state:
// the comment and overview verbs over a wrapped comment, a clean tree, a CRLF overview and a base commit;
// the overview verb over a branch that merged its parent twice;
// the test-tier verb over an uncommitted break and a base git cannot read;
// and the plan gate and validate-plan agreeing on the overview's headroom.
func TestLintVerbs_OverPlainRepositories(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	t.Run("CommentsAndOverviewOverARepository", lintStepCommentsAndOverview)
	t.Run("OverviewOverABranchThatMergedItsParent", lintStepParentMerge)
	t.Run("TestTiersOverARepository", lintStepTestTiers)
	t.Run("PlanGateAndValidatePlanAgreeOnHeadroom", lintStepHeadroomParity)
}

// lintStepCommentsAndOverview walks one repository through a wrapped comment, a clean tree and a base commit.
// After the clean tree, lint-pattern reads an untouched overview with CRLF line endings.
// The steps that run both verbs assert that lint-comments and lint-pattern agree on the same tree.
// A later step checks that lint-comments --base also reports an uncommitted edit.
// The last ones run lint-limits before and after the repository declares a cap on help texts.
func lintStepCommentsAndOverview(t *testing.T) {
	dir := t.TempDir()
	gitkit.Git(t, dir, "init", "-q")
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatalf("WriteFile(%s): %v", name, err)
		}
	}
	overviewOfSize := func(size int, lineEnd string) string {
		return strings.Repeat("x", size-len(lineEnd)) + lineEnd
	}
	// The committed overview holds many short lines and stays under the headroom line.
	// Its CRLF form would cross that line if each line end were read as two bytes.
	committedOverview := strings.Repeat(strings.Repeat("x", 9)+"\n", (pattern.HeadroomBytes-100)/10)
	grownOverview := overviewOfSize(pattern.HeadroomBytes+50, "\n")
	write("clean.go", "package p\n\n// a comment that ends here.\nfunc Clean() {}\n")
	write("PATTERN.md", committedOverview)
	lintCommitAll(t, dir, "clean")
	base := gitkit.Git(t, dir, "rev-parse", "HEAD")

	c := &loomCLI{location: hubLocationAt(t, dir, ""), env: shedrecipe.Env{
		WorktreeRoot:          dir,
		CommentLintExtensions: func() ([]string, error) { return []string{".go"}, nil },
	}}
	lint := func(t *testing.T, verb string, args ...string) (int, envelope.Envelope) {
		t.Helper()
		cmd := c.lintCommentsCmd()
		switch verb {
		case "lint-pattern":
			cmd = c.lintPatternCmd()
		case "lint-limits":
			cmd = c.lintLimitsCmd()
		}
		var out bytes.Buffer
		exitCode := clihelp.Execute(cmd, &out, args)
		return exitCode, envelope.Decode(t, out.String())
	}

	write("wrapped.go", "package p\n\n// a comment that wraps in the\n// middle of a sentence.\nfunc Wrapped() {}\n")
	write("PATTERN.md", grownOverview)
	t.Run("AWrappedNewCommentFailsWithItsFileLineAndText", func(t *testing.T) {
		exitCode, env := lint(t, "lint-comments")
		if exitCode != 1 || env.OK {
			t.Fatalf("exit code = %d, ok = %v; want 1, false", exitCode, env.OK)
		}
		findings, _ := env.Raw["findings"].([]any)
		if want := []any{"wrapped.go:3: wrapped break: // a comment that wraps in the"}; !slices.Equal(findings, want) {
			t.Errorf("findings = %v; want %v", findings, want)
		}
		if got, _ := env.Raw["worktree"].(string); got != dir {
			t.Errorf("worktree = %q; want %q", got, dir)
		}
	})
	t.Run("AnOverviewGrownPastTheLineFailsWithTheBytesToCut", func(t *testing.T) {
		exitCode, env := lint(t, "lint-pattern")
		if exitCode != 1 || env.OK {
			t.Fatalf("exit code = %d, ok = %v; want 1, false", exitCode, env.OK)
		}
		findings, _ := env.Raw["findings"].([]any)
		if len(findings) != 1 || !strings.Contains(findings[0].(string), "cut 50 bytes") {
			t.Errorf("findings = %v; want one message naming 50 bytes to cut", findings)
		}
	})

	if err := os.Remove(filepath.Join(dir, "wrapped.go")); err != nil {
		t.Fatalf("Remove(wrapped.go): %v", err)
	}
	write("PATTERN.md", committedOverview)
	t.Run("ACleanTreeSucceeds", func(t *testing.T) {
		for _, verb := range []string{"lint-comments", "lint-pattern"} {
			if exitCode, env := lint(t, verb); exitCode != 0 || !env.OK {
				t.Errorf("%s: exit code = %d, ok = %v; want 0, true", verb, exitCode, env.OK)
			}
		}
	})

	write("PATTERN.md", strings.ReplaceAll(committedOverview, "\n", "\r\n"))
	t.Run("AnUntouchedOverviewWithCRLFLineEndingsSucceeds", func(t *testing.T) {
		if exitCode, env := lint(t, "lint-pattern"); exitCode != 0 || !env.OK {
			t.Errorf("exit code = %d, ok = %v; want 0, true", exitCode, env.OK)
		}
	})

	write("wrapped.go", "package p\n\n// a comment that wraps in the\n// middle of a sentence.\nfunc Wrapped() {}\n")
	write("PATTERN.md", grownOverview)
	lintCommitAll(t, dir, "wrapped")
	t.Run("BaseLintsTheWorkingTreeAgainstABaseCommit", func(t *testing.T) {
		for _, verb := range []string{"lint-comments", "lint-pattern"} {
			if exitCode, env := lint(t, verb); exitCode != 0 || !env.OK {
				t.Errorf("%s worktree form: exit code = %d, ok = %v; want 0, true for a committed tree", verb, exitCode, env.OK)
			}
			exitCode, env := lint(t, verb, "--base", base)
			if exitCode != 1 || env.OK {
				t.Fatalf("%s --base form: exit code = %d, ok = %v; want 1, false", verb, exitCode, env.OK)
			}
			if findings, _ := env.Raw["findings"].([]any); len(findings) != 1 {
				t.Errorf("%s findings = %v; want the one finding", verb, findings)
			}
		}
	})

	write("edited.go", "package p\n\n// an uncommitted comment that wraps in the\n// middle of a sentence.\nfunc Edited() {}\n")
	t.Run("LintCommentsBaseLintsUncommittedEditsToo", func(t *testing.T) {
		exitCode, env := lint(t, "lint-comments", "--base", base)
		if exitCode != 1 || env.OK {
			t.Fatalf("exit code = %d, ok = %v; want 1, false", exitCode, env.OK)
		}
		findings, _ := env.Raw["findings"].([]any)
		want := []any{
			"edited.go:3: wrapped break: // an uncommitted comment that wraps in the",
			"wrapped.go:3: wrapped break: // a comment that wraps in the",
		}
		if !slices.Equal(findings, want) {
			t.Errorf("findings = %v; want %v", findings, want)
		}
	})

	write("verb.go", "package p\n\nvar verb = Command{Long: \"12345678901\"}\n")
	if exitCode, env := lint(t, "lint-limits"); exitCode != 0 || !env.OK {
		t.Errorf("lint-limits with no cap declared: exit code = %d, ok = %v, error = %q; want 0, true", exitCode, env.OK, env.Error)
	}
	write("cap_test.go", "package p\n\n//lym:help-cap\nconst helpCap = 10\n")
	exitCode, env := lint(t, "lint-limits")
	findings, _ := env.Raw["findings"].([]any)
	if exitCode != 1 || env.OK || len(findings) != 1 || !strings.HasPrefix(findings[0].(string), "verb.go:3: the help text is 11 bytes") {
		t.Errorf("lint-limits over a help text past the cap: exit code = %d, ok = %v, findings = %v; want 1, false and one naming verb.go:3", exitCode, env.OK, findings)
	}
}

// lintStepParentMerge lints the overview of a branch from its merge base after it merged its parent.
// Both sides grow the overview from 200 bytes under the headroom line, the branch in its first line and main in its last.
// The branch merges main twice and then grows the overview 20 bytes further, uncommitted:
// the finding tells to cut those 20 bytes, so the size the second merge left is the base of the branch's own growth.
func lintStepParentMerge(t *testing.T) {
	const (
		branchGrowth       = 150
		parentGrowth       = 150
		secondParentGrowth = 30
		laterGrowth        = 20
		wantCut            = "cut 20 bytes"
	)
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		return gitkit.Git(t, dir, args...)
	}
	commitOverview := func(branchGrowth, parentGrowth int) {
		t.Helper()
		writeOverview(t, dir, lintTwoSidedOverview(branchGrowth, parentGrowth))
		git("add", "--", "PATTERN.md")
		git("commit", "-q", "-m", "overview", "--", "PATTERN.md")
	}
	git("init", "-q", "-b", "main")
	commitOverview(0, 0)
	git("checkout", "-q", "-b", "work")
	commitOverview(branchGrowth, 0)
	git("checkout", "-q", "main")
	commitOverview(0, parentGrowth)
	git("checkout", "-q", "work")
	git("merge", "-q", "--no-edit", "main")
	git("checkout", "-q", "main")
	commitOverview(0, parentGrowth+secondParentGrowth)
	git("checkout", "-q", "work")
	git("merge", "-q", "--no-edit", "main")
	writeOverview(t, dir, lintTwoSidedOverview(branchGrowth+laterGrowth, parentGrowth+secondParentGrowth))

	c := &loomCLI{env: shedrecipe.Env{WorktreeRoot: dir}}
	var out bytes.Buffer
	exitCode := clihelp.Execute(c.lintPatternCmd(), &out, []string{"--base", git("merge-base", "HEAD", "main")})
	env := envelope.Decode(t, out.String())
	findings, _ := env.Raw["findings"].([]any)
	if exitCode != 1 || len(findings) != 1 || !strings.HasSuffix(findings[0].(string), wantCut) {
		t.Errorf("exit code = %d, findings = %v; want 1 and one finding ending in %q", exitCode, findings, wantCut)
	}
}

// writeOverview writes content to PATTERN.md in dir.
func writeOverview(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "PATTERN.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// lintTwoSidedOverview returns an overview 200 bytes under the headroom line plus the growth of each side.
// The lines between the first and the last keep a merge of the two sides free of conflicts.
func lintTwoSidedOverview(branchGrowth, parentGrowth int) string {
	const firstLine = 100
	between := "\n" + strings.Repeat("m\n", 8)
	lastLine := pattern.HeadroomBytes - 200 - firstLine - len(between) - len("\n")
	return strings.Repeat("b", firstLine+branchGrowth) + between + strings.Repeat("p", lastLine+parentGrowth) + "\n"
}

// lintStepTestTiers lints one repository with an uncommitted break and against a base git cannot read.
func lintStepTestTiers(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		gitkit.Git(t, dir, args...)
	}
	git("init", "-q")
	git("commit", "-q", "--allow-empty", "-m", "base")

	c := &loomCLI{env: shedrecipe.Env{WorktreeRoot: dir}}
	lint := func(t *testing.T, args ...string) (int, envelope.Envelope) {
		t.Helper()
		var out bytes.Buffer
		exitCode := clihelp.Execute(c.lintTiersCmd(), &out, args)
		return exitCode, envelope.Decode(t, out.String())
	}
	wantFindings := []any{"bare_test.go: TestBare does not open with tiergate.Require(t, N) naming its tier"}

	if err := os.WriteFile(filepath.Join(dir, "bare_test.go"), []byte("package p\n\nimport \"testing\"\n\nfunc TestBare(t *testing.T) {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Run("AnUncommittedBreakFailsWithItsFinding", func(t *testing.T) {
		exitCode, env := lint(t)
		if exitCode != 1 || env.OK {
			t.Fatalf("exit code = %d, ok = %v; want 1, false", exitCode, env.OK)
		}
		if findings, _ := env.Raw["findings"].([]any); !slices.Equal(findings, wantFindings) {
			t.Errorf("findings = %v; want %v", findings, wantFindings)
		}
	})

	t.Run("ABaseGitCannotReadIsAnErrorEnvelope", func(t *testing.T) {
		exitCode, env := lint(t, "--base", "no-such-revision")
		if exitCode != 1 || env.OK {
			t.Fatalf("exit code = %d, ok = %v; want 1, false", exitCode, env.OK)
		}
		const wantPrefix = "loom: lint test tiers in "
		const wantCause = "impactset: list the files changed since no-such-revision"
		if !strings.HasPrefix(env.Error, wantPrefix) || !strings.Contains(env.Error, wantCause) {
			t.Errorf("error = %q; want it to open with %q and hold %q", env.Error, wantPrefix, wantCause)
		}
	})
}

// lintStepHeadroomParity drives NewPlanGate and `validate-plan` over a branch, each row over a repository of its own.
// The branch already grew PATTERN.md under the headroom line, and the plan has a card fencing an entry line.
// Both read the base through loomshed.PatternBaseReader over the told merge base.
// A line that grows the projection past the line is stuck on both.
func lintStepHeadroomParity(t *testing.T) {
	const shortEntry = "- `PATTERN-a` — short."
	tests := []struct {
		name       string
		fencedLine string
		want       parityVerdict
	}{
		{"LineGrowingTheProjectionPastTheHeadroomLine", "- `PATTERN-a` — " + strings.Repeat("l", 200), verdictStuck},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			anchorPath, worktreeRoot := t.TempDir(), t.TempDir()
			gitkit.Git(t, worktreeRoot, "init", "-b", "main")
			gitkit.Git(t, worktreeRoot, "config", "user.email", "test@test.com")
			gitkit.Git(t, worktreeRoot, "config", "user.name", "Test")
			firstCommit := gitkit.CommitFile(t, worktreeRoot, "PATTERN.md", lintPatternOverviewOfSize(pattern.HeadroomBytes-100, shortEntry), "overview under the line")
			gitkit.CommitFile(t, worktreeRoot, "PATTERN.md", lintPatternOverviewOfSize(pattern.HeadroomBytes-60, shortEntry), "overview grown, still under the line")

			plankit.Write(t, filepath.Join(anchorPath, "_lym", "plan"), plankit.Plan{
				Approved: true,
				Language: "none",
				Cards: []plankit.Card{{
					Number:  1,
					Slug:    "validate-fixture",
					Summary: "a minimal fixture card",
					Groups:  []plankit.Group{{Label: "Create", Targets: []string{"fixture-output.txt"}}},
					Intent:  "minimal fixture card for validate-plan tests.\n\n```\n" + tt.fencedLine + "\n```",
					Commit:  "1: validate-fixture",
				}},
			})
			c := &loomCLI{location: hubLocationAt(t, anchorPath, ""), env: shedrecipe.Env{
				PlanIndex:       planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", nil),
				AnchorPath:      anchorPath,
				WorktreeRoot:    worktreeRoot,
				VerifyMergeBase: func() (string, error) { return firstCommit, nil },
			}}

			pc := loomshed.PlanContext{PatternBase: loomshed.PatternBaseReader(c.env.WorktreeRoot, c.env.AnchorPath, c.env.VerifyMergeBase), AnchorPath: c.env.AnchorPath}
			result, err := loomshed.NewPlanGate(c.env.AnchorPath, c.env.WorktreeRoot, c.env.RunScratchDir, planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", nil), pc)()
			pv := producerVerdict(result, err)
			var out bytes.Buffer
			clihelp.Execute(c.validatePlanCmd(), &out, nil)
			cv := cliVerdict(envelope.Decode(t, out.String()))

			if pv != tt.want || cv != tt.want {
				t.Errorf("verdicts: gate = %q (result=%+v, err=%v), CLI = %q (raw=%q); want both %q", pv, result, err, cv, out.String(), tt.want)
			}
			if tt.want == verdictStuck && (!strings.Contains(result.Findings, "pattern-headroom") || !strings.Contains(out.String(), "pattern-headroom")) {
				t.Errorf("want pattern-headroom in both the gate findings %q and the verb output %q", result.Findings, out.String())
			}
		})
	}
}
