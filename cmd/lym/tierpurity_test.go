// tierpurity_test.go enforces the Test Tier Purity Invariant: a `tier0` *_test.go file performs no expensive spawn.
// A file is `tier0` when its tests' opening tiergate.Require, or tiercheck.Require in the network module, names tier 0.
// A support file, holding no test function, is not scanned, as its helpers may serve any tier in the one test binary.

package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/tierlint"
)

// tmuxTier is the lowest tier whose tests may start a tmux server.
const tmuxTier = 2

// allowedSpawners lists the files and directories that may contain a banned spawn token in a tier0 test file.
// Each entry is a module-relative, slash-separated file path, or a directory path ending in "/", with a one-line reason.
var allowedSpawners = []scankit.Entry{
	{Key: "internal/proc/", Why: "process control is the package's subject — its tests must spawn"},
	{Key: "cmd/lym/tierpurity_test.go", Why: "contains the banned token strings as its own test data"},
	{Key: "cmd/lym/llmtier_test.go", Why: "contains the banned `exec.Command` token string as its own fixture data (LLM-tier guard)"},
	{Key: "internal/testcover/spawnscan_test.go", Why: "contains the banned `exec.Command` token string as fixture source for the spawn scan, which only parses it"},
	{Key: "cmd/lym/hermeticenv_test.go", Why: "contains the banned token strings as its own test data (Hermetic Git Test Environment Invariant guard)"},
	{Key: "cmd/lym/ghguard_test.go", Why: "contains the banned `exec.Command`/`exec.CommandContext` token strings as its own scan data (GitHub Auth Invariant guard)"},
	{Key: "cmd/lym/boardguard_test.go", Why: "contains the banned `exec.Command`/`exec.CommandContext` token strings as its own scan data (Fabric Git Invariant board-guard)"},
	{Key: "cmd/lym/rawgitmutation_test.go", Why: "contains the banned `gitexec.Run`/`exec.Command` token strings as its own scan data (Fabric Git Invariant raw-git-mutation guard)"},
	{Key: "cmd/lym/checkedcall_test.go", Why: "contains the banned `gitexec.RunGit`/`exec.Command` token strings as its own scan data (gitexec Checked-Call Invariant guard)"},
	{Key: "internal/testkit/tmuxkit/serverenviron_test.go", Why: "references the kit's spawn-free ServerEnviron, a pure environment filter that starts no server"},
	{Key: "cmd/lym/spawnobservability_test.go", Why: "contains the banned `exec.Command`/`exec.CommandContext` token strings as its own scan data (Live-Substrate Spawn Observability guard)"},
	{Key: "cmd/lym/interactivespawn_test.go", Why: "contains the banned `exec.Command`/`exec.CommandContext` token strings as fixture source for the headless-spawn scan, which only parses it (`PATTERN-reed-panes` guard)"},
	{Key: "cmd/lym/networkowner_test.go", Why: "contains the banned `exec.Command` token strings as fixture source for the network module's owner scan, which only parses it"},
	{Key: "cmd/lym/tentstart_test.go", Why: "contains the banned `exec.Command`/`exec.CommandContext` token strings as scan data and fixture source for the tent-start guard, which only parses it"},
}

// allowedTmuxkitOutsideTmuxTier lists tier1 test files that reference a tmux spawn.
// Each entry gives a reason the file starts no server.
var allowedTmuxkitOutsideTmuxTier = []scankit.Entry{}

// bannedTokens are the spawning names a tier0 *_test.go file may not contain.
// A token ending in a name matches that whole name only, never a longer name it prefixes,
// so every spawning name is a token of its own, such as each gitexec run function and exec.CommandContext.
// A token ending in a dot bans every name of its package.
// The gitkit spawn, every gitkit export except the hermetic-environment helper, is not a token here;
// gitkitSpawnReference (cmd/lym/gitkitspawn_test.go) defines it once.
// The tmuxkit spawn is not a token here either;
// tmuxkitSpawnReference (cmd/lym/tmuxkitspawn_test.go) defines it once.
// It is every tmuxkit export and testmain's KillServer.
// Comment and string-literal mentions trip the guard too, which is accepted:
// rename the mention or make the file's tests tier1.
// hubforge.NewHub is banned, since it builds a real hub.
// hubforge.SeedConfig and hubforge.SeedFabricConfig need no entries of their own:
// both take a *Hub that only NewHub can produce.
// hubforge.CopyHub and hubforge.SharedHub are banned the same way, since each builds a real hub on first use.
// Of quarry's methods, only DeltaGit spawns a process, so the token names DeltaGit alone.
// The token catches only a direct textual DeltaGit call,
// so a test that calls a planglyph wrapper reaching DeltaGit transitively still passes.
var bannedTokens = []string{
	"gitexec.Run",
	"gitexec.RunGit",
	"gitexec.RunGitContext",
	"gitexec.RunContext",
	"gitexec.RunStdin",
	"gitexec.RunWithinContext",
	"gitexec.RunWithEnv",
	"gitexec.RunWithEnvContext",
	"exec.Command",
	"exec.CommandContext",
	"execkit.Command",
	"execkit.CommandContext",
	"fsizekit.RunUnderLimit",
	"hubforge.NewHub",
	"hubforge.CopyHub",
	"hubforge.SharedHub",
	"DeltaGit",
	"lymbin.",
	"spawn.Command",
	"spawn.Run",
	"spawn.Start",
	"spawn.Output",
	"spawn.OutputQuiet",
	"gitstore.Run",
	"gitstore.InitEmpty",
	"gitstore.TakePack",
	"gitstore.CheckOutTree",
	"gitstore.VersionLine",
	"farmstart.Run",
	"farmstart.StartFarm",
	"farmstart.StartUnprivilegedFarm",
	"farmstart.StartSSHD",
}

// TestTierPurity_UntaggedTestsSpawnNothing enforces test tier purity on every `*_test.go` file under the module root.
// A tier0 file fails on a banned spawn token or a long literal sleep,
// and a tier1 file fails on a tmuxkit spawn reference, unless the matching allowlist lists it.
// It also fails if gitexec exports a run function that has no token of its own in `bannedTokens`.
//
//lym:guard
//lym:only darn-guards finalize
func TestTierPurity_UntaggedTestsSpawnNothing(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	spawners := scankit.NewAllowlist(allowedSpawners)
	sleepers := scankit.NewAllowlist(allowedLongSleepers)
	tmuxless := scankit.NewAllowlist(allowedTmuxkitOutsideTmuxTier)
	var failures []string

	scanned := scankit.Walk(t, scankit.Options{Filter: scankit.Test}, func(f *scankit.File) {
		file := f.AST(t, scankit.SharedMode)
		failures = append(failures, tierPurityFailures(f.Rel, f.FileSet(), f.Data, file, spawners, sleepers, tmuxless)...)
	})
	scankit.RequireFloor(t, scanned, 20, "tier purity guard")
	spawners.RequireNoStale(t)
	sleepers.RequireNoStale(t)
	tmuxless.RequireNoStale(t)

	if len(failures) > 0 {
		t.Errorf("`PATTERN-test-speed` violated:\n%s", strings.Join(failures, "\n"))
	}

	for _, name := range gitexecRunFunctions(t) {
		if runToken := "gitexec." + name; !slices.Contains(bannedTokens, runToken) {
			t.Errorf("gitexec exports run function %s, but bannedTokens has no %q token — add it to bannedTokens in cmd/lym/tierpurity_test.go", name, runToken)
		}
	}
}

// gitexecRunFunctions returns every exported package-level gitexec function or variable name that starts with "Run".
// Each such name starts git, so each needs a spawn token of its own under whole-name matching.
// That includes the names in the package's in-package test files,
// since a test hook they export is callable as gitexec.Name.
func gitexecRunFunctions(t *testing.T) []string {
	t.Helper()
	dir := filepath.Join(scankit.Root(t), "internal", "gitexec")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read gitexec sources: %v", err)
	}
	var names []string
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, entry.Name()), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("parse gitexec source: %v", err)
		}
		if file.Name.Name != "gitexec" {
			continue
		}
		for _, decl := range file.Decls {
			switch decl := decl.(type) {
			case *ast.FuncDecl:
				if decl.Recv == nil {
					names = appendRunName(names, decl.Name)
				}
			case *ast.GenDecl:
				if decl.Tok != token.VAR {
					continue
				}
				for _, spec := range decl.Specs {
					for _, name := range spec.(*ast.ValueSpec).Names {
						names = appendRunName(names, name)
					}
				}
			}
		}
	}
	return names
}

// appendRunName appends name to names when it is exported and starts with "Run".
func appendRunName(names []string, name *ast.Ident) []string {
	if name.IsExported() && strings.HasPrefix(name.Name, "Run") {
		return append(names, name.Name)
	}
	return names
}

// tierPurityFailures returns the Test Tier Purity failures of one test file:
// rel is its module-relative path, data its source, file its parse and fset the file set holding the parse's positions.
// A support file holding no test function yields none.
// A tier0 file fails on a banned spawn token or a long literal sleep unless the matching allowlist lists it;
// a tier1 file fails on a tmuxkit spawn reference unless tmuxless lists it.
func tierPurityFailures(rel string, fset *token.FileSet, data []byte, file *ast.File, spawners, sleepers, tmuxless *scankit.Allowlist) []string {
	if len(tierlint.TestFunctions(file)) == 0 {
		return nil
	}
	var failures []string
	tierCall := "tiergate.Require"
	if underNetworkModule(rel) {
		tierCall = "tiercheck.Require"
	}
	if tier := impactset.FileTier(file); tier > 0 {
		if ref, found := tmuxkitSpawnReference(string(data)); found && tier < tmuxTier && !tmuxless.Allowed(rel) {
			failures = append(failures, fmt.Sprintf(
				"%s: references tmuxkit spawn %q in a tier%d test file — make its tests tier2 with %s(t, 2), or split the reed-starting half into a tier2 file",
				rel, ref, tier, tierCall,
			))
		}
		return failures
	}

	bannedTok, bad := firstBannedToken(data)
	if !bad {
		bannedTok, bad = gitkitSpawnReference(string(data))
	}
	if !bad {
		bannedTok, bad = tmuxkitSpawnReference(string(data))
	}
	if bad && !spawners.Allowed(rel) {
		failures = append(failures, fmt.Sprintf(
			"%s: contains banned token %q in a tier0 test file — make the spawning tests tier1 or higher with %s in a file of their own, or add an allowedSpawners entry in cmd/lym/tierpurity_test.go with a reason",
			rel, bannedTok, tierCall,
		))
	}

	// Sleep guard is an independent check and must still run for every tier0 file.
	if !sleepers.Allowed(rel) {
		if evidence, found := findLongLiteralSleep(fset, file); found {
			failures = append(failures, fmt.Sprintf(
				"%s: contains a literal time.Sleep(...) of >= 1s in a tier0 test file (%s) — move it to a tier1 test, shrink the duration, or add an allowedLongSleepers entry in cmd/lym/tiersleep_test.go with a reason",
				rel, evidence,
			))
		}
	}
	return failures
}

func TestTierPurityFailures(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const rel = "p/a_test.go"
	const requireImport = "package p\n\nimport \"github.com/Knatte18/loomyard/internal/testkit/tiergate\"\n\n"
	tests := []struct {
		name         string
		src          string
		allowTmuxkit bool
		want         string
	}{
		{"SupportFileIsSkipped", "package p\n\nfunc helper() { exec.Command(\"git\") }\n", false, ""},
		{"Tier0FileWithoutSpawn", "package p\n\nfunc TestA(t *testing.T) {}\n", false, ""},
		{"Tier0FileWithBannedToken", "package p\n\nfunc TestA(t *testing.T) { exec.Command(\"git\") }\n", false, "banned token \"exec.Command\""},
		{"Tier0FileWithALongerBannedName", "package p\n\nfunc TestA(t *testing.T) { exec.CommandContext(ctx, \"git\") }\n", false, "banned token \"exec.CommandContext\""},
		{"Tier0FileCallingRunGitIsJudgedByItsOwnToken", "package p\n\nfunc TestA(t *testing.T) { gitexec.RunGit(nil, \"\") }\n", false, "banned token \"gitexec.RunGit\""},
		{"Tier1FileReferencingTmuxkitSpawn", requireImport + "func TestA(t *testing.T) {\n\ttiergate.Require(t, 1)\n\ttmuxkit.Socket(t)\n}\n", false, "tmuxkit spawn \"tmuxkit.Socket\""},
		{"Tier1FileOnTheTmuxkitAllowlist", requireImport + "func TestA(t *testing.T) {\n\ttiergate.Require(t, 1)\n\ttmuxkit.Socket(t)\n}\n", true, ""},
		{"Tier2FileReferencingTmuxkitSpawn", requireImport + "func TestA(t *testing.T) {\n\ttiergate.Require(t, 2)\n\ttmuxkit.Socket(t)\n}\n", false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, rel, tt.src, scankit.SharedMode)
			if err != nil {
				t.Fatal(err)
			}
			var tmuxEntries []scankit.Entry
			if tt.allowTmuxkit {
				tmuxEntries = append(tmuxEntries, scankit.Entry{Key: rel, Why: "fixture"})
			}
			got := tierPurityFailures(rel, fset, []byte(tt.src), file, scankit.NewAllowlist(nil), scankit.NewAllowlist(nil), scankit.NewAllowlist(tmuxEntries))
			if tt.want == "" {
				if len(got) != 0 {
					t.Errorf("tierPurityFailures() = %q; want none", got)
				}
				return
			}
			if len(got) != 1 || !strings.Contains(got[0], tt.want) {
				t.Errorf("tierPurityFailures() = %q; want one failure containing %q", got, tt.want)
			}
		})
	}
}

//testtiming:keep proves the TestTierPurity_UntaggedTestsSpawnNothing guard fires on a whole banned name and on no longer one
func TestFirstBannedToken_MatchesWholeNames(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name string
		src  string
		want bool
	}{
		{"direct DeltaGit call", "package p\n\nfunc f() { repo.DeltaGit(from, to, \".\") }\n", true},
		{"token at the end of the source", "package p\n\n// DeltaGit", true},
		{"longer name the token prefixes", "package p\n\nfunc f() { repo.DeltaGitStats(from, to) }\n", false},
		{"package qualifier token bans every name", "package p\n\nfunc f() { lymbin.Build(t) }\n", true},
		{"no banned token at all", "package p\n\nfunc f() { repo.Resolve(targets) }\n", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, got := firstBannedToken([]byte(tt.src))
			if got != tt.want {
				t.Errorf("firstBannedToken(%q) bad = %v; want %v", tt.src, got, tt.want)
			}
		})
	}
}

// firstBannedToken returns the first `bannedTokens` entry, in declared order, that appears in data as a whole name.
// It reports whether an entry was found.
func firstBannedToken(data []byte) (string, bool) {
	content := string(data)
	for _, token := range bannedTokens {
		if containsWholeName(content, token) {
			return token, true
		}
	}
	return "", false
}

// containsWholeName reports whether token appears in content with no identifier character right after it.
// A token ending in a dot matches wherever it appears, since what follows it is the name it qualifies.
func containsWholeName(content, token string) bool {
	for start := 0; ; {
		index := strings.Index(content[start:], token)
		if index < 0 {
			return false
		}
		end := start + index + len(token)
		if strings.HasSuffix(token, ".") || end == len(content) || !isIdentifierByte(content[end]) {
			return true
		}
		start = end
	}
}

// isIdentifierByte reports whether b can continue a Go identifier;
// every byte of a multi-byte UTF-8 rune counts, since a Go identifier may hold a non-ASCII letter.
func isIdentifierByte(b byte) bool {
	return b == '_' || b >= utf8.RuneSelf || ('a' <= b && b <= 'z') || ('A' <= b && b <= 'Z') || ('0' <= b && b <= '9')
}
