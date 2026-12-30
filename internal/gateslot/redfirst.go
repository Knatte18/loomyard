// redfirst.go holds the call, exit codes and record names of `lym gate red-first`.

package gateslot

import (
	"path"
	"strings"
)

// RedFirstGreenExit is the exit code of a `lym gate red-first` call.
// Every test the diff adds or changes passed on the base in that call.
// It means the fix's test would have passed before the fix.
const RedFirstGreenExit = 3

// RedFirstNoTestExit is the exit code of a `lym gate red-first` call whose diff adds or changes no test.
// A diff whose tests cannot be told takes RedFirstUnjudgedExit instead.
const RedFirstNoTestExit = 4

// RedFirstUnjudgedExit is the exit code of a `lym gate red-first` call that cannot judge the diff's tests on the base.
// The cause is a test of a language whose row names the red-first kind none or that no tier of the gate key is of,
// or a C# change whose tests no filter selects by name or no tier of the gate key can run.
// So is a C# change with no changed test method but with a changed file whose tests cannot be told.
// Such a file is a test project's data file, or its F# or Visual Basic code.
// It is also a C# change whose tier run or its build ran and discovered no test.
// A refused run is no such run, nor is one that says nothing of why no test ran:
// a passing one with no test summary, or a failing one with no restore or build error, crash or other known end.
// It is also a test that fails in a checkout of the base with and without the change, as one that reads an ignored file.
// No test of another language of the hub was red in that call.
// It counts as a pass, since no check can show the test red there and the writer cannot change that.
const RedFirstUnjudgedExit = 5

// BugLabel is the board label of an entry whose run must show its fix's test failing on the merge base.
const BugLabel = "bug"

// NoTestSeamTitle opens the title of the decision record's added entry that names a bug no test can reach.
// The parent records that entry as its stop, and the red-first gate then passes without running the call.
const NoTestSeamTitle = "No test seam"

// NoBugFixedTitle opens the title of the decision record's added entry that names a bug-labelled entry fixing no bug.
// Such an entry only adds tests that pin existing behaviour, so its tests pass on the merge base by design.
// The parent records that entry, and the red-first gate then passes without running the call.
const NoBugFixedTitle = "No bug fixed"

// LiftsRedFirst reports whether an added entry titled title records why the red-first check does not apply.
// The title opens with NoTestSeamTitle or NoBugFixedTitle, compared case-insensitively.
func LiftsRedFirst(title string) bool {
	lower := strings.ToLower(strings.TrimSpace(title))
	return strings.HasPrefix(lower, strings.ToLower(NoTestSeamTitle)) || strings.HasPrefix(lower, strings.ToLower(NoBugFixedTitle))
}

// proseExtension is the extension of a prose file, which holds no code a test could show failing before a fix.
const proseExtension = ".md"

// ProseOnly reports whether a diff that changes the slash-separated paths changes only prose.
// Such a fix has no code a red-first test could reach, so it passes the red-first gate without a record.
// An empty diff changes nothing and is not prose-only.
func ProseOnly(paths []string) bool {
	if len(paths) == 0 {
		return false
	}
	for _, changed := range paths {
		if path.Ext(changed) != proseExtension {
			return false
		}
	}
	return true
}

// RedFirstCall renders the call that checks that the diff's tests fail on the merge base.
// It is `lym gate red-first --gate <key>`, and runs the tiers of the named gate key.
func RedFirstCall(key string) string {
	return "lym gate red-first --gate " + key
}
