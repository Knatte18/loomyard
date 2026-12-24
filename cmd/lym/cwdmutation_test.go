// cwdmutation_test.go guards the integration test files migrated onto the cwd-context seam,
// `clihelp.ExecuteIn` with `lymcwd.WithCwd`: under the `PATTERN-cwd-resolution` invariant,
// each must drive its module through that seam at an explicit cwd and never call `t.Chdir` or `os.Chdir`.

package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// cwdMutationSubjectFiles is the explicitly named per-file subject set of this guard.
// Each entry is a module-relative, slash-separated path with the reason it belongs to the set.
// A file joins only once it is migrated onto the seam, and its entry asserts that its chdir removal is complete and durable.
// A file off the set is outside the guard entirely.
// Name each file, never a package prefix:
// a per-package subject would make the allowlist larger than the guarded set, which inverts the point of a guard.
var cwdMutationSubjectFiles = []scankit.Entry{
	{Key: "internal/fabriccli/cli_test.go", Why: "migrated onto the clihelp.ExecuteIn seam"},
	{Key: "internal/configcli/configcli_integration_test.go", Why: "migrated onto the clihelp.ExecuteIn seam"},
	{Key: "internal/idecli/cli_test.go", Why: "migrated onto the clihelp.ExecuteIn seam"},
	{Key: "internal/reedcli/cli_integration_test.go", Why: "migrated onto the clihelp.ExecuteIn seam"},
}

// cwdMutationBannedTokens are the raw substrings a guarded file may not contain, unless it is allowlisted.
// Both spellings are banned, because a wrapper around the bare "os.Chdir(" call would pass a check for "t.Chdir(" alone.
var cwdMutationBannedTokens = []string{"t.Chdir(", "os.Chdir("}

// cwdMutationAllowlist exempts subject-set files whose cwd mutation is itself the assertion under test.
// Its keys are module-relative, slash-separated paths, and each value is the reason.
// It is empty while no subject-set file asserts on a moved cwd.
var cwdMutationAllowlist = []scankit.Entry{}

//lym:guard
//lym:watch internal/fabriccli/cli_test.go internal/configcli/configcli_integration_test.go
//lym:watch internal/idecli/cli_test.go internal/reedcli/cli_integration_test.go
//lym:watch internal/testkit/scankit/*.go
func TestCwdMutation_MigratedFilesStayChdirFree(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	subjects := scankit.NewAllowlist(cwdMutationSubjectFiles)
	allow := scankit.NewAllowlist(cwdMutationAllowlist)
	var scanned int
	var failures []string

	scankit.Walk(t, scankit.Options{Filter: scankit.Test}, func(f *scankit.File) {
		if !subjects.Allowed(f.Rel) {
			return
		}
		scanned++

		if allow.Allowed(f.Rel) {
			return
		}

		if tok, found := firstCwdMutationToken(string(f.Data)); found {
			failures = append(failures, fmt.Sprintf(
				"%s: contains banned cwd-mutation token %q -- a subject-set file must drive the module through clihelp.ExecuteIn at an explicit cwd instead of moving the process (see `PATTERN-cwd-resolution`), or add a cwdMutationAllowlist entry in cmd/lym/cwdmutation_test.go with a reason",
				f.Rel, tok,
			))
		}
	})

	// Vacuous-scan protection: every subject-set entry must be found on disk.
	// A missing entry means the subject set, or a path within it, has drifted.
	scankit.RequireFloor(t, scanned, len(cwdMutationSubjectFiles), "cwd mutation guard")
	subjects.RequireNoStale(t)
	allow.RequireNoStale(t)

	if len(failures) > 0 {
		t.Errorf("`PATTERN-cwd-resolution` violated:\n%s", strings.Join(failures, "\n"))
	}
}

// firstCwdMutationToken returns the first banned token, in declared order, found as a raw substring of content.
// Its second result reports whether any was found.
func firstCwdMutationToken(content string) (string, bool) {
	for _, tok := range cwdMutationBannedTokens {
		if strings.Contains(content, tok) {
			return tok, true
		}
	}
	return "", false
}

//testtiming:keep proves the TestCwdMutation_MigratedFilesStayChdirFree guard fires on a planted violation
//lym:guard
//lym:watch internal/testkit/scankit/*.go
func TestCwdMutationGuard_NotVacuous(t *testing.T) {
	tiergate.Require(t, 0)
	planted := "func TestPlanted(t *testing.T) {\n\tt.Chdir(t.TempDir())\n}\n"
	if tok, found := firstCwdMutationToken(planted); !found || tok != "t.Chdir(" {
		t.Fatalf("firstCwdMutationToken(planted) = (%q, %v); want (\"t.Chdir(\", true) -- the guard's matcher would be vacuous", tok, found)
	}
}
