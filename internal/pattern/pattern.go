// pattern.go holds the PATTERN active check and the role-keyed directive read.
// Directive picks the stencil for a Role and fills it with the PATTERN overview.

package pattern

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// patternFileName is the filename of the PATTERN overview.
const patternFileName = "PATTERN.md"

// patternDirName is the directory of background files beside the overview.
// The directive stencils spell the directory as the fixed literal "pattern/" rather than using this constant.
const patternDirName = "pattern"

// worktreeRootDir is the slash-separated spelling of the worktree root among the directories PATTERN is looked for in.
const worktreeRootDir = "."

// overviewMarker is the marker a directive stencil that inlines the PATTERN overview carries, filled with that overview.
// The judge's and the fixer's stencils carry none and point at PATTERN.md instead.
const overviewMarker = "pattern_overview"

// changesMarker is the optional marker every directive stencil carries, filled with the rendered declared changes.
const changesMarker = "pattern_changes"

// changesFragmentStencil is the name of the stencil that renders the declared changes;
// its one required marker is changesListMarker.
const changesFragmentStencil = "pattern-fragment-changes"

// changesListMarker is the fragment's marker, filled with the declared bullet lines.
const changesListMarker = "pattern_change_list"

// File returns the path of the PATTERN overview in dir.
func File(dir string) string {
	return filepath.Join(dir, patternFileName)
}

// TreeDirs returns the directories PATTERN is looked for in, in order, each slash-separated and relative to worktreeRoot.
// The anchor at anchorPath comes first.
// The worktree root follows, since a repository that kept PATTERN in its root is read there until it moves PATTERN.
// An anchor at the worktree root, or one outside it, gives the root alone.
func TreeDirs(anchorPath, worktreeRoot string) []string {
	rel, err := filepath.Rel(worktreeRoot, anchorPath)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return []string{worktreeRootDir}
	}
	return []string{filepath.ToSlash(rel), worktreeRootDir}
}

// InTree reports whether repoPath is the PATTERN overview or a background file in one of dirs.
// repoPath and dirs are slash-separated and relative to the worktree root.
func InTree(repoPath string, dirs []string) bool {
	for _, dir := range dirs {
		if repoPath == path.Join(dir, patternFileName) || strings.HasPrefix(repoPath, path.Join(dir, patternDirName)+"/") {
			return true
		}
	}
	return false
}

// ReadOverview returns the PATTERN overview of the worktree at worktreeRoot whose anchor is anchorPath.
// It reads the overview at the anchor and, when the anchor holds none, at the worktree root.
// It returns nil when neither holds one; an absent path and a directory in the overview's place hold none.
// A stat error other than not-existing, or a read error of an existing overview, is returned.
func ReadOverview(anchorPath, worktreeRoot string) ([]byte, error) {
	for _, dir := range TreeDirs(anchorPath, worktreeRoot) {
		data, present, err := readOverviewIn(filepath.Join(worktreeRoot, filepath.FromSlash(dir)))
		if err != nil || present {
			return data, err
		}
	}
	return nil, nil
}

// Role identifies which agent-facing directive variant to render.
type Role int

// The directive variants the package renders, one per agent shape.
const (
	// RoleImplementer selects the pre-edit checklist for any agent that edits code.
	RoleImplementer Role = iota + 1
	// RoleReviewFix selects the reviewer variant for the burler review half.
	RoleReviewFix
	// RoleOrchestrator selects the forking-only variant for webster's Master session.
	RoleOrchestrator
	// RoleDesigner selects the design variant for the agent that decides a task before any plan exists.
	RoleDesigner
	// RoleJudge selects the variant for the Bouncer judge, which weighs findings and never opens the artifacts.
	RoleJudge
	// RoleFixer selects the variant for a cold gate fixer, which fixes the failures a gate reports.
	RoleFixer
)

// The background pointer "pattern/" stays a fixed literal in the directive stencil files;
// it is never interpolated from patternDirName or any path.
// That keeps fixed-string equality and substring comparisons meaningful in tests, including consumer template tests.
//
// Each Role's directive stencil name is a constant, so each name is written exactly once.
const (
	implementerDirectiveStencil  = "pattern-directive-implementer"
	reviewFixDirectiveStencil    = "pattern-directive-review-fix"
	orchestratorDirectiveStencil = "pattern-directive-orchestrator"
	designerDirectiveStencil     = "pattern-directive-designer"
	judgeDirectiveStencil        = "pattern-directive-judge"
	fixerDirectiveStencil        = "pattern-directive-fixer"
)

// statFile and readFile are the stat and read calls the overview read makes.
// They are variables rather than direct os calls so that tests can simulate a stat or read failure.
// This works on every platform and needs no process privilege.
// Production code never reassigns them.
var (
	statFile = os.Stat
	readFile = os.ReadFile
)

// Directive returns the role's directive text to inject into the agent's prompt.
// It is read from stencilsDir and stripped of its leading banner.
// It carries the PATTERN overview inlined at its marker;
// the text of RoleJudge and RoleFixer carries no overview and points at PATTERN.md.
// The overview is read at anchorPath and, when the anchor holds none, at worktreeRoot.
// declared is the task's declared PATTERN changes as rendered bullet lines;
// a non-empty declared adds the declared-changes fragment after the overview, and nil or empty adds nothing.
// It returns ("", nil) with no read attempted for an empty worktreeRoot, and for an inactive PATTERN:
// no overview at either path, a directory in its place, or whitespace-only content.
// An unknown or zero role also returns ("", nil), and the stencil is never read.
// It returns ("", err) when stat fails with an error other than not-existing, or when reading the overview fails.
// It also returns ("", err) when PATTERN is active, the role is known, and a stencil read or fill fails.
// Any other content is inlined verbatim, however malformed; format violations are the checker's job.
func Directive(anchorPath, worktreeRoot, stencilsDir string, role Role, declared []string) (string, error) {
	if worktreeRoot == "" {
		return "", nil
	}

	var name string
	switch role {
	case RoleImplementer:
		name = implementerDirectiveStencil
	case RoleReviewFix:
		name = reviewFixDirectiveStencil
	case RoleOrchestrator:
		name = orchestratorDirectiveStencil
	case RoleDesigner:
		name = designerDirectiveStencil
	case RoleJudge:
		name = judgeDirectiveStencil
	case RoleFixer:
		name = fixerDirectiveStencil
	default:
		// An unknown or zero Role renders no directive and attempts no read.
		return "", nil
	}

	overview, err := ReadOverview(anchorPath, worktreeRoot)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(string(overview)) == "" {
		return "", nil
	}

	content, err := stencilstore.Read(stencilsDir, name)
	if err != nil {
		// stencilstore.Read's error already names the stencil and its base directory,
		// so this wrap adds only the package prefix.
		return "", fmt.Errorf("pattern: directive stencil: %w", err)
	}
	changes, err := renderChanges(stencilsDir, declared)
	if err != nil {
		return "", err
	}
	return fillDirective(name, string(content), string(overview), changes)
}

// FillDirective renders a directive from stencil text and overview text already in hand.
// It strips the stencil's leading banner and fills the overview marker.
// Its optional changes marker is filled with nothing.
// A whitespace-only overview is an inactive PATTERN and returns ("", nil).
// A fill failure is returned wrapped with stencilName, which appears only in that error text.
func FillDirective(stencilName, stencilText, overview string) (string, error) {
	return fillDirective(stencilName, stencilText, overview, "")
}

// fillDirective strips the stencil's leading banner and fills the overview and changes markers.
// A whitespace-only overview returns ("", nil).
func fillDirective(stencilName, stencilText, overview, changes string) (string, error) {
	if strings.TrimSpace(overview) == "" {
		return "", nil
	}
	values := map[string]string{overviewMarker: overview, changesMarker: changes}
	filled, err := stencil.FillOptional([]byte(stencil.StripLeadingComment(stencilText)), values, []string{changesMarker})
	if err != nil {
		return "", fmt.Errorf("pattern: fill directive stencil %q: %w", stencilName, err)
	}
	return string(filled), nil
}

// renderChanges returns the declared-changes fragment filled with the declared bullet lines joined by newlines.
// It returns ("", nil) with no stencil read when declared is empty.
// A fragment read or fill failure is returned wrapped.
func renderChanges(stencilsDir string, declared []string) (string, error) {
	if len(declared) == 0 {
		return "", nil
	}
	content, err := stencilstore.Read(stencilsDir, changesFragmentStencil)
	if err != nil {
		return "", fmt.Errorf("pattern: changes fragment stencil: %w", err)
	}
	filled, err := stencil.Fill([]byte(stencil.StripLeadingComment(string(content))), map[string]string{changesListMarker: strings.Join(declared, "\n")})
	if err != nil {
		return "", fmt.Errorf("pattern: fill changes fragment stencil %q: %w", changesFragmentStencil, err)
	}
	return string(filled), nil
}

// readOverviewIn returns the content of the overview in dir and reports whether dir holds one.
// An absent path or a directory in the overview's place holds none.
// A stat error other than not-existing, or a read error on an existing file, is returned.
func readOverviewIn(dir string) ([]byte, bool, error) {
	overviewPath := File(dir)
	info, err := statFile(overviewPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("pattern: stat %s: %w", overviewPath, err)
	}
	// A directory named PATTERN.md is not an overview, so it is treated as absent.
	if info.IsDir() {
		return nil, false, nil
	}
	data, err := readFile(overviewPath)
	if err != nil {
		return nil, false, fmt.Errorf("pattern: read %s: %w", overviewPath, err)
	}
	return data, true, nil
}
