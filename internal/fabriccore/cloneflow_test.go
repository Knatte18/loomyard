// cloneflow_test.go tests the flow of a clone and the verdict it ends in.

package fabriccore_test

import (
	"errors"
	"maps"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCloneFlow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	failure := errors.New("failed")
	two := fabriclayout.CloneOptions{WeftURL: "records-url", WarpURL: "code-url"}
	one := fabriclayout.CloneOptions{WeftURL: "records-url"}
	seed := fabriclayout.CloneOptions{WeftURL: "code-url", SingleRepo: true, Shortname: "lx"}
	with := func(opts fabriclayout.CloneOptions, change func(*fabriclayout.CloneOptions)) fabriclayout.CloneOptions {
		change(&opts)
		return opts
	}
	reset := func(opts fabriclayout.CloneOptions) fabriclayout.CloneOptions {
		return with(opts, func(o *fabriclayout.CloneOptions) { o.Reset = true })
	}

	// base holds the facts of a clone of a records store lym has bound, as every read of it would find them.
	base := func(opts fabriclayout.CloneOptions) fabriccore.CloneFacts {
		return fabriccore.CloneFacts{
			Cwd: "/into", Options: opts, AnchorFile: ".marker", StaleAnchorFile: ".old-marker", Subpath: ".",
			Name: "app", HubPath: "/into/hub", CodePath: "/into/hub/app", RecordsPath: "/into/hub/app-records",
			Binding: "code-url", ShortnameFound: true, RecordedShortname: "lx", LooksLikeRecords: true,
			CodeBranch: "trunk", SubpathIsDir: true,
		}
	}
	// after is the snapshot of a clone that has made the reads of fields, as change leaves its facts.
	after := func(opts fabriclayout.CloneOptions, fields []fabriccore.Field, change func(*fabriccore.CloneFacts), outcomes ...fabriccore.Outcome) fabriccore.Snapshot {
		facts := base(opts)
		facts.Read = map[fabriccore.Field]bool{}
		for _, field := range fields {
			facts.Read[field] = true
		}
		if change != nil {
			change(&facts)
		}
		return fabriccore.Snapshot{Clone: facts, Outcomes: outcomes}
	}
	fields := func(list ...fabriccore.Field) []fabriccore.Field { return list }

	args := fields(fabriccore.FieldCloneArgs)
	twoHub := fields(fabriccore.FieldCloneArgs, fabriccore.FieldCloneHub)
	twoRead := fields(fabriccore.FieldCloneArgs, fabriccore.FieldCloneHub, fabriccore.FieldCloneProbe)
	layout := fields(fabriccore.FieldCloneArgs, fabriccore.FieldCloneLayout)
	oneProbe := fields(fabriccore.FieldCloneArgs, fabriccore.FieldCloneLayout, fabriccore.FieldCloneProbe)
	oneRead := append(oneProbe[:3:3], fabriccore.FieldCloneHub)
	seedRead := append(layout[:2:2], fabriccore.FieldCloneHub)
	code := append(twoRead[:3:3], fabriccore.FieldCloneCode)
	anchored := append(code[:4:4], fabriccore.FieldCloneAnchor)
	primed := append(anchored[:5:5], fabriccore.FieldClonePrime)
	seedCode := append(seedRead[:3:3], fabriccore.FieldCloneCode)
	joined := func(f *fabriccore.CloneFacts) { f.OriginHoldsBoard = true }

	refusal := func(reason, wayForward string) fabriccore.Answer {
		return fabriccore.Answer{Refusal: &fabriccore.Refusal{Reason: reason, WayForward: wayForward}}
	}
	list := func(actions ...fabriccore.Action) fabriccore.Answer { return fabriccore.Answer{Actions: actions} }
	done := fabriccore.Answer{}
	preLock := func(field fabriccore.Field) fabriccore.Answer { return read(fabriccore.PhasePreLock, field) }
	origin := func(field fabriccore.Field) fabriccore.Answer { return read(fabriccore.PhaseOrigin, field) }

	hubReset := fabriccore.Action{Kind: fabriccore.ActionHubReset, Path: "/into/hub"}
	create := fabriccore.Action{Kind: fabriccore.ActionHubCreate, Path: "/into/hub"}
	cloneCode := fabriccore.Action{Kind: fabriccore.ActionRepoClone, Store: fabriccore.StoreCode, Ref: "code-url", Path: "/into/hub/app"}
	hook := fabriccore.Action{Kind: fabriccore.ActionHookInstall}
	cloneRecords := fabriccore.Action{Kind: fabriccore.ActionRepoClone, Store: fabriccore.StoreRecords, Ref: "records-url", Path: "/into/hub/app-records"}
	initRecords := func(url string) fabriccore.Action {
		return fabriccore.Action{Kind: fabriccore.ActionRecordsStoreInit, Ref: url, Path: "/into/hub/app-records"}
	}
	primary := fabriccore.Action{Kind: fabriccore.ActionRecordsPrimary, Path: "/into/hub/app-records", Ref: "trunk"}
	boardDir := fabriclayout.BoltDir("/into/hub")
	board := func(branch string) fabriccore.Action {
		return fabriccore.Action{Kind: fabriccore.ActionBoardWorktree, Path: boardDir, Ref: branch}
	}
	excludes := fabriccore.Action{Kind: fabriccore.ActionExcludeWrite, Path: boardDir}
	scratch := fabriccore.Action{Kind: fabriccore.ActionScratchDir, Path: fabriclayout.HubScratchDir("/into/hub")}
	marker := fabriccore.Action{Kind: fabriccore.ActionAnchorMarkerCommit, Path: "/into/hub/app-records", Paths: []string{"."}, Message: "fabric clone: record anchor"}
	binding := func(url string) fabriccore.Action {
		return fabriccore.Action{Kind: fabriccore.ActionBindingWrite, Path: boardDir, Ref: url}
	}
	shortname := fabriccore.Action{Kind: fabriccore.ActionShortnameWrite, Path: boardDir, Ref: "lx"}
	teardown := list(fabriccore.Action{Kind: fabriccore.ActionHubTeardown, Path: "/into/hub"})

	made := []fabriccore.Action{create, cloneCode}
	stores := []fabriccore.Action{hook, cloneRecords, primary, board("trunk"), excludes, scratch}
	through := append(made[:2:2], stores...)
	fresh := func(f *fabriccore.CloneFacts) {
		f.WriteBinding, f.ShortnameFound, f.RecordedShortname, f.Options.Shortname, f.FreshBind = true, false, "", "lx", true
	}
	records := []fabriccore.Action{marker, binding("code-url"), shortname}
	all := append(through[:8:8], records...)
	allDone := ranActions(false, all...)

	checkFlow(t, fabriccore.CloneRule, []flowRow{
		{"AsksTheArguments", after(two, nil, nil), preLock(fabriccore.FieldCloneArgs)},
		{"NoDirectory", after(two, args, func(f *fabriccore.CloneFacts) { f.DirErr, f.Options.WeftURL = failure, "" }), done},
		{"NoRecordsURL", after(fabriclayout.CloneOptions{DiscardWork: true}, args, nil), done},
		{"DiscardWorkWithoutReset", after(with(two, func(o *fabriclayout.CloneOptions) { o.DiscardWork = true }), args,
			func(f *fabriccore.CloneFacts) { f.SubpathErr = failure }),
			refusal("--discard-work only widens --reset", "way forward: pass --reset with it, or leave it out")},
		{"UnusableSubpath", after(with(seed, func(o *fabriclayout.CloneOptions) { o.WarpURL = "second" }), args,
			func(f *fabriccore.CloneFacts) { f.SubpathErr = failure }), done},
		{"SingleRepoWithTwoURLs", after(with(seed, func(o *fabriclayout.CloneOptions) { o.WarpURL, o.Shortname = "second", "" }), args, nil),
			refusal("--single-repo takes the code repository's URL alone", "way forward: give --single-repo one URL, the code repository")},
		{"SingleRepoWithoutShortname", after(with(seed, func(o *fabriclayout.CloneOptions) { o.Shortname = "" }), args, nil),
			refusal("a fresh --single-repo clone needs the repo's shortname: pass --shortname <shortname>, 2-6 characters matching [a-z][a-z0-9]{1,5}, e.g. lym fabric clone --single-repo --shortname lx <code-url>", "")},

		{"TwoURLsAskTheHubFirst", after(two, args, nil), preLock(fabriccore.FieldCloneHub)},
		{"TwoURLsThenProbe", after(two, twoHub, nil), origin(fabriccore.FieldCloneProbe)},
		{"OneURLAsksTheLayout", after(one, args, nil), origin(fabriccore.FieldCloneLayout)},
		{"LayoutRefused", after(one, layout, func(f *fabriccore.CloneFacts) { f.LayoutErr = failure }), done},
		{"DerivedAsksTheProbeFirst", after(one, layout, nil), origin(fabriccore.FieldCloneProbe)},
		{"DerivedThenHub", after(one, oneProbe, nil), preLock(fabriccore.FieldCloneHub)},
		{"SeedAsksTheHubAndNoProbe", after(seed, layout, nil), preLock(fabriccore.FieldCloneHub)},
		{"JoinAsksTheHubAndNoProbe", after(one, layout, joined), preLock(fabriccore.FieldCloneHub)},

		{"UnderivableNameOfTwoURLs", after(two, twoHub, func(f *fabriccore.CloneFacts) { f.Name = "" }), done},
		{"UnderivableNameOfASeed", after(seed, seedRead, func(f *fabriccore.CloneFacts) { f.Name = "" }), done},
		{"UnderivableNameOfADerivedURL", after(one, oneRead, func(f *fabriccore.CloneFacts) { f.Name = "" }), done},
		{"WholeHubStands", after(two, twoHub, func(f *fabriccore.CloneFacts) {
			f.HubStands, f.HubCompleted, f.MoveAside = true, true, "move it"
		}), refusal("hub already exists at /into/hub and is whole", "way forward: work in it, or move it")},
		{"HalfBuiltHubStands", after(two, twoHub, func(f *fabriccore.CloneFacts) { f.HubStands = true }),
			refusal("hub already exists at /into/hub", "way forward: replace it with `lym fabric clone records-url code-url --into /into --reset`")},
		{"HubWithWorkStands", after(two, twoHub, func(f *fabriccore.CloneFacts) {
			f.HubStands, f.MoveAside = true, "move it"
			f.HubWork = fabriccore.HubWork{InUse: []string{"a pair"}}
		}), refusal("hub already exists at /into/hub and holds work origin lacks: a pair", "way forward: land or remove that work, or move it")},
		{"ResetTargetRefused", after(reset(two), twoHub, func(f *fabriccore.CloneFacts) { f.HubStands, f.HubErr = true, failure }), done},
		{"DerivedResetAsksNoTarget", after(reset(one), oneRead, func(f *fabriccore.CloneFacts) { f.HubStands = true }), list(hubReset, create, cloneCode)},

		{"ProbeFailed", after(two, twoRead, func(f *fabriccore.CloneFacts) { f.ProbeErr = failure }), done},
		{"BindingRefused", after(two, twoRead, func(f *fabriccore.CloneFacts) { f.BindingErr, f.ShortnameErr = failure, failure }), done},
		{"InvalidShortnameAheadOfADifferingRecord", after(two, twoRead, func(f *fabriccore.CloneFacts) {
			f.ShortnameErr, f.Options.Shortname = failure, "other"
		}), done},
		{"DifferingShortname", after(two, twoRead, func(f *fabriccore.CloneFacts) { f.Options.Shortname = "other" }),
			refusal(`this repo's recorded shortname is "lx", not "other"`, "refusing to change it (`lym fabric shortname` cannot change a recorded shortname either) — drop --shortname, or pass --shortname lx")},
		{"BootstrapGuard", after(two, twoRead, func(f *fabriccore.CloneFacts) { f.WriteBinding, f.LooksLikeRecords = true, false }),
			refusal("refusing to bootstrap records-url as a weft: its history carries neither .marker on weft:main or main-weft nor an empty tree — check the argument order, clone now takes <weft-url> [<warp-url>]", "")},

		{"SubpathAskedBeforeAReset", after(reset(two), twoRead, func(f *fabriccore.CloneFacts) { f.HubStands, f.SubpathExplicit = true, true }),
			origin(fabriccore.FieldCloneSubpath)},
		{"SubpathNotAskedOverNoHub", after(reset(two), twoRead, func(f *fabriccore.CloneFacts) { f.SubpathExplicit = true }),
			list(hubReset, create, cloneCode)},
		{"SubpathNotAskedOfASeed", after(reset(seed), seedRead, func(f *fabriccore.CloneFacts) {
			f.HubStands, f.SubpathExplicit, f.Binding = true, true, ""
		}), list(hubReset, create, cloneCode)},
		{"SubpathRefusedBeforeAReset", after(reset(two), append(twoRead[:3:3], fabriccore.FieldCloneSubpath), func(f *fabriccore.CloneFacts) {
			f.HubStands, f.SubpathExplicit, f.SubpathBeforeErr = true, true, failure
		}), done},
		{"FailedReset", after(reset(two), twoRead, nil, ranActions(true, hubReset)...), done},
		{"FailedCreate", after(two, twoRead, nil, ranActions(true, create)...), done},

		{"Makes", after(two, twoRead, nil), list(create, cloneCode)},
		{"AsksTheCode", after(two, twoRead, nil, ranActions(false, made...)...), preLock(fabriccore.FieldCloneCode)},
		{"MakesTheStores", after(two, code, nil, ranActions(false, made...)...), list(stores...)},
		{"MakesASeedsStores", after(seed, seedCode, nil, ranActions(false, made...)...),
			list(hook, initRecords("code-url"), primary, board(fabriclayout.OneRepositoryBoardBranch), excludes, scratch)},
		{"AsksTheAnchor", after(two, code, nil, ranActions(false, through...)...), preLock(fabriccore.FieldCloneAnchor)},
		{"AJoinAsksTheBoardRecords", after(one, append(oneRead[:2:2], fabriccore.FieldCloneHub, fabriccore.FieldCloneCode), joined,
			ranActions(false, made[0], made[1], hook, initRecords("records-url"), primary, board(fabriclayout.OneRepositoryBoardBranch), excludes, scratch)...),
			preLock(fabriccore.FieldCloneBoardRecords)},
		{"CreatesTheAnchorAndRecords", after(two, anchored, fresh, ranActions(false, through...)...), list(records...)},
		{"AdoptsTheAnchor", after(two, anchored, func(f *fabriccore.CloneFacts) { f.AnchorMarked, f.RecordedAnchor = true, "." },
			ranActions(false, through...)...), preLock(fabriccore.FieldClonePrime)},
		{"AsksThePrime", after(two, anchored, fresh, allDone...), preLock(fabriccore.FieldClonePrime)},
		{"Cloned", after(two, primed, fresh, allDone...), done},

		{"FailedCodeClone", after(two, twoRead, nil, ranActions(true, made...)...), teardown},
		{"FailedHookOrStore", after(two, code, nil, ranActions(true, through[:4]...)...), teardown},
		{"FailedBoard", after(two, code, nil, ranActions(true, through[:6]...)...), teardown},
		{"FailedExcludes", after(two, code, nil, ranActions(true, through[:7]...)...), teardown},
		{"FailedScratchDir", after(two, code, nil, ranActions(true, through...)...), teardown},
		{"FailedMarker", after(two, anchored, fresh, ranActions(true, all[:9]...)...), teardown},
		{"FailedBinding", after(two, anchored, fresh, ranActions(true, all[:10]...)...), teardown},
		{"FailedShortname", after(two, anchored, fresh, ranActions(true, all...)...), teardown},
		{"UncheckedOutCode", after(two, code, func(f *fabriccore.CloneFacts) { f.UncheckedOutErr = failure }, ranActions(false, made...)...), teardown},
		{"StaleMarker", after(two, anchored, func(f *fabriccore.CloneFacts) { f.StaleAnchor = true }, ranActions(false, through...)...), teardown},
		{"FailedPrime", after(two, primed, func(f *fabriccore.CloneFacts) { fresh(f); f.PrimeErr = failure }, allDone...), teardown},
		{"ToreDown", after(two, code, func(f *fabriccore.CloneFacts) { f.UncheckedOutErr = failure },
			ranActions(false, create, cloneCode, teardown.Actions[0])...), done},
		{"FailedTeardownEndsTheFlow", after(two, code, func(f *fabriccore.CloneFacts) { f.UncheckedOutErr = failure },
			ranActions(true, create, cloneCode, teardown.Actions[0])...), done},
	})

	// The causes a teardown takes from the facts, and the stops whose texts name no way forward.
	causes := []struct {
		name     string
		snapshot fabriccore.Snapshot
		want     string
	}{
		{"NoRecordsURL", after(fabriclayout.CloneOptions{}, args, nil), "weft URL is required"},
		{"UnderivableNameOfTwoURLs", after(two, twoHub, func(f *fabriccore.CloneFacts) { f.Name = "" }),
			"could not derive repo name from warp URL code-url"},
		{"UnderivableNameOfASeed", after(seed, seedRead, func(f *fabriccore.CloneFacts) { f.Name = "" }),
			"could not derive repo name from URL code-url"},
		{"UnderivableNameOfADerivedURL", after(one, oneRead, func(f *fabriccore.CloneFacts) { f.Name = "" }),
			"could not derive repo name from warp URL code-url recorded in the " + fabriclayout.WarpBindingFileName + " binding on weft:main"},
		{"KeptReadError", after(two, code, func(f *fabriccore.CloneFacts) { f.CodeBranchErr = failure }), "failed"},
		{"OtherAnchorRecorded", after(two, anchored, func(f *fabriccore.CloneFacts) {
			f.AnchorMarked, f.RecordedAnchor, f.Subpath, f.SubpathExplicit = true, "back", "front", true
		}), `requested --subpath "front" does not match the recorded anchor "back" for this hub`},
		{"SubpathMissing", after(two, anchored, func(f *fabriccore.CloneFacts) { f.SubpathIsDir = false }),
			`subpath "." does not exist as a directory in the cloned warp repo`},
		{"StaleMarker", after(two, anchored, func(f *fabriccore.CloneFacts) { f.StaleAnchor = true }),
			"found stale .old-marker marker with no .marker beside it at " + boardDir + "; in an existing hub, commit .marker holding the old marker's content at the root of the weft remote's records branch " +
				fabriclayout.RecordsBranchName("trunk") + " from the prime's weft worktree and push it, remove .old-marker from the " + fabriclayout.BoltDirName + " worktree, commit and push that, then retry this clone"},
	}
	for _, tt := range causes {
		t.Run("Cause"+tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.CloneVerdict(tt.snapshot).Err; got == nil || got.Error() != tt.want {
				t.Errorf("CloneVerdict().Err = %v; want %q", got, tt.want)
			}
		})
	}

	t.Run("VerdictOfASeedMarksIt", func(t *testing.T) {
		t.Parallel()
		snapshot := after(seed, append(seedCode[:4:4], fabriccore.FieldCloneAnchor, fabriccore.FieldClonePrime), func(f *fabriccore.CloneFacts) {
			f.ShortnameFound, f.RecordedShortname, f.Binding = false, "", ""
			f.OriginHeads = maps.Clone(map[string]string{fabriclayout.RecordsBranchName("trunk"): "tip"})
		})
		want := fabriccore.CloneOutcome{
			Anchor: ".", WarpURL: "code-url", BindingRecorded: true, Shortname: "lx", ShortnameRecorded: true,
			Seeded: true, PrimeRecordsBranch: fabriclayout.RecordsBranchName("trunk"), ObservedTip: "tip",
		}
		if got := fabriccore.CloneVerdict(snapshot); got != want {
			t.Errorf("CloneVerdict() = %+v; want %+v", got, want)
		}
	})
}
