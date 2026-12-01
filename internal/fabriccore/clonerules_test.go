// clonerules_test.go tests the rules of a clone's refusals and ways forward, its work check, shortname and anchor.

package fabriccore_test

import (
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCloneRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	args := fabriclayout.CloneOptions{WeftURL: "weft-url", WarpURL: "code-url"}
	const reset = "lym fabric clone weft-url code-url --into /w --reset"
	const moveAside = "move it aside"
	inUse := fabriccore.HubWork{InUse: []string{"the pair worktree /w/hub/pt"}, Stores: []string{"a stash in /w/hub/r"}}
	stores := fabriccore.HubWork{Stores: []string{"a stash in /w/hub/r"}}
	const storesWayForward = "push or commit that work, or remove it yourself; or move it aside; or replace the hub and lose that work with `" +
		reset + " --discard-work`"

	// text is what a refusal prints, empty for no refusal.
	text := func(refusal *fabriccore.Refusal) string {
		if refusal == nil {
			return ""
		}
		return refusal.Error()
	}
	shortname := func(recorded string, found bool, supplied string, freshBind bool) []any {
		effective, write, warning, refusal := fabriccore.ResolveShortname(recorded, found, supplied, freshBind)
		return []any{effective, write, warning, text(refusal)}
	}

	tests := []struct {
		name      string
		got, want any
	}{
		{"ResetCommand", fabriccore.CloneResetCommand("/w", args), reset},
		{"ResetCommandWithEveryFlag", fabriccore.CloneResetCommand("/w", fabriclayout.CloneOptions{
			SingleRepo: true, Shortname: "lx", Subpath: "sub", ForceBootstrap: true, WeftURL: "code-url", DiscardWork: true,
		}), "lym fabric clone --single-repo --shortname lx --subpath sub --force-bootstrap code-url --into /w --reset --discard-work"},

		{"AllListsTheUsesFirst", inUse.All(), []string{"the pair worktree /w/hub/pt", "a stash in /w/hub/r"}},
		{"WayForwardOfAHubInUse", fabriccore.HubWorkWayForward("/w", moveAside, args, inUse), "land or remove that work, or move it aside"},
		{"WayForwardOfStoreWork", fabriccore.HubWorkWayForward("/w", moveAside, args, stores), storesWayForward},

		{"NamedIgnoredPaths", fabriccore.NamedIgnoredWork("/d", []string{"a", "b"}), "ignored files in /d: a, b"},
		{"NamedIgnoredPathsAreCapped", fabriccore.NamedIgnoredWork("/d", []string{"a", "b", "c", "d", "e", "f", "g"}),
			"ignored files in /d: a, b, c, d, e and 2 more"},

		{"IgnoredFileIsWork", fabriccore.IgnoredPathIsWork("build/out", nil, true), true},
		{"EarlierLockFile", fabriccore.IgnoredPathIsWork("x/board.json.swaplock", nil, true), false},
		{"EarlierLockFileWhereNoneIsLeft", fabriccore.IgnoredPathIsWork("x/board.json.swaplock", nil, false), true},
		{"DirectoryOfALockFilesName", fabriccore.IgnoredPathIsWork("board.lock/", nil, true), true},
		{"CacheDirectory", fabriccore.IgnoredPathIsWork("sub/.lym/", nil, false), false},
		{"RecordsLockSegment", fabriccore.IgnoredPathIsWork(".weft/lock", nil, false), false},
		{"WrittenPath", fabriccore.IgnoredPathIsWork("sub/view", []string{"sub/view"}, false), false},
		{"UnderAWrittenPath", fabriccore.IgnoredPathIsWork("sub/view/a", []string{"sub/view"}, false), false},
		{"BesideAWrittenPath", fabriccore.IgnoredPathIsWork("sub/viewer", []string{"sub/view"}, false), true},

		{"FreshWithoutShortname", shortname("", false, "", true), []any{"", false, "",
			"a fresh clone needs the repo's shortname: pass --shortname <shortname>, 2-6 characters matching [a-z][a-z0-9]{1,5}, e.g. lym fabric clone --shortname lx <weft-url> <warp-url>"}},
		{"FreshWithShortname", shortname("", false, "lx", true), []any{"lx", true, "", ""}},
		{"RecordDerives", shortname("lx", true, "", false), []any{"lx", false, "", ""}},
		{"RecordEqualToSupplied", shortname("lx", true, "lx", false), []any{"lx", false, "", ""}},
		{"BoundWithoutRecordTakesShortname", shortname("", false, "lx", false), []any{"lx", true, "", ""}},
		{"BoundWithoutRecordOrShortnameWarns", shortname("", false, "", false), []any{"", false,
			"this weft records no repo shortname, so no strand can be named until one is set; way forward: run `lym fabric shortname <shortname>` in the hub", ""}},

		{"AnchorMatched", text(fabriccore.AdoptRecordedAnchor("sub", "on b", "sub", true)), ""},
		{"AnchorMismatched", text(fabriccore.AdoptRecordedAnchor("sub", "on b", ".", true)),
			`requested --subpath "." does not match the recorded anchor "sub" for this hub`},
		{"AnchorUnrequested", text(fabriccore.AdoptRecordedAnchor("sub", "on b", "", false)), ""},

		{"SubpathAgainstTheRecordedAnchor", text(fabriccore.SubpathBeforeReset(true, "sub", "on b", "other", true)),
			`requested --subpath "other" does not match the recorded anchor "sub" for this hub`},
		{"SubpathTheCodeCheckoutLacks", text(fabriccore.SubpathBeforeReset(false, "", "", "other", false)),
			`subpath "other" does not exist as a directory in the cloned warp repo`},
		{"SubpathTheCodeCheckoutHolds", text(fabriccore.SubpathBeforeReset(false, "", "", "other", true)), ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if !reflect.DeepEqual(tt.got, tt.want) {
				t.Errorf("got %#v; want %#v", tt.got, tt.want)
			}
		})
	}
}
