// cloneflow_test.go tests the flow of a clone and the verdict it ends in.

package fabriccore_test

import (
	"errors"
	"reflect"
	"strings"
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
	reset := func(opts fabriclayout.CloneOptions) fabriclayout.CloneOptions {
		opts.Reset = true
		return opts
	}

	// after returns the snapshot of a clone that has made the reads of fields, as change leaves its facts.
	// The clone is of a records store lym has bound.
	after := func(opts fabriclayout.CloneOptions, fields []fabriccore.Field, change func(*fabriccore.CloneFacts), outcomes ...fabriccore.Outcome) fabriccore.Snapshot {
		facts := fabriccore.CloneFacts{
			Cwd: "/into", Options: opts, AnchorFile: ".marker", StaleAnchorFile: ".old-marker", Subpath: ".",
			Name: "app", HubPath: "/into/hub", CodePath: "/into/hub/app", RecordsPath: "/into/hub/app-records",
			Binding: "code-url", ShortnameFound: true, RecordedShortname: "lx", LooksLikeRecords: true,
			CodeBranch: "trunk", SubpathIsDir: true, Read: map[fabriccore.Field]bool{},
		}
		for _, field := range fields {
			facts.Read[field] = true
		}
		if change != nil {
			change(&facts)
		}
		return fabriccore.Snapshot{Clone: facts, Outcomes: outcomes}
	}

	args := []fabriccore.Field{fabriccore.FieldCloneArgs}
	twoHub := append(args[:1:1], fabriccore.FieldCloneHub)
	twoRead := append(twoHub[:2:2], fabriccore.FieldCloneProbe)
	layout := append(args[:1:1], fabriccore.FieldCloneLayout)
	oneRead := append(layout[:2:2], fabriccore.FieldCloneProbe, fabriccore.FieldCloneHub)
	code := append(twoRead[:3:3], fabriccore.FieldCloneCode)
	anchored := append(code[:4:4], fabriccore.FieldCloneAnchor)
	primed := append(anchored[:5:5], fabriccore.FieldClonePrime)
	seedCode := append(layout[:2:2], fabriccore.FieldCloneHub, fabriccore.FieldCloneCode)

	list := func(actions ...fabriccore.Action) fabriccore.Answer { return fabriccore.Answer{Actions: actions} }
	done := fabriccore.Answer{}

	hubReset := func(opts fabriclayout.CloneOptions) fabriccore.Action {
		return fabriccore.Action{Kind: fabriccore.ActionHubReset, Path: "/into/hub", Clone: &opts}
	}
	create := func(opts fabriclayout.CloneOptions) fabriccore.Action {
		return fabriccore.Action{Kind: fabriccore.ActionHubCreate, Path: "/into/hub", Clone: &opts}
	}
	cloneCode := fabriccore.Action{Kind: fabriccore.ActionRepoClone, Store: fabriccore.StoreCode, Ref: "code-url", Path: "/into/hub/app"}
	cloneDerived := cloneCode
	cloneDerived.Message = "named in " + fabriclayout.WarpBindingFileName + " on the records repository's default branch"
	cloneRecords := fabriccore.Action{Kind: fabriccore.ActionRepoClone, Store: fabriccore.StoreRecords, Ref: "records-url", Path: "/into/hub/app-records"}
	initRecords := fabriccore.Action{Kind: fabriccore.ActionRecordsStoreInit, Ref: "code-url", Path: "/into/hub/app-records"}
	primary := fabriccore.Action{Kind: fabriccore.ActionRecordsPrimary, Path: "/into/hub/app-records", Ref: "trunk"}
	primaryOne := primary
	primaryOne.OneRepository = true
	boardDir := fabriclayout.BoltDir("/into/hub")
	board := func(branch string) fabriccore.Action {
		return fabriccore.Action{Kind: fabriccore.ActionBoardWorktree, Path: boardDir, Ref: branch, Paths: []string{"/into/hub/app-records"}}
	}
	excludes := fabriccore.Action{Kind: fabriccore.ActionExcludeWrite, Path: boardDir}
	scratch := fabriccore.Action{Kind: fabriccore.ActionScratchDir, Path: fabriclayout.HubScratchDir("/into/hub")}
	teardown := list(fabriccore.Action{Kind: fabriccore.ActionHubTeardown, Path: "/into/hub", Owner: fabriccore.OwnedCreated, Dirt: fabriccore.DirtyNone})

	made := []fabriccore.Action{create(two), cloneCode}
	stores := []fabriccore.Action{cloneRecords, primary, board("trunk"), excludes, scratch}
	through := append(made[:2:2], stores...)
	fresh := func(f *fabriccore.CloneFacts) {
		f.WriteBinding, f.ShortnameFound, f.RecordedShortname, f.Options.Shortname, f.FreshBind = true, false, "", "lx", true
	}
	records := []fabriccore.Action{
		{Kind: fabriccore.ActionAnchorMarkerCommit, Path: "/into/hub/app-records", Paths: []string{"."}, Message: "fabric clone: record anchor"},
		{Kind: fabriccore.ActionBindingWrite, Path: boardDir, Ref: "code-url"},
		{Kind: fabriccore.ActionShortnameWrite, Path: boardDir, Ref: "lx"},
	}
	allDone := ranActions(false, append(through[:7:7], records...)...)

	checkFlow(t, fabriccore.CloneRule, []flowRow{
		// A reset removes the standing hub, so everything the clone may still refuse is read ahead of it.
		{"AResetProbesOriginFirst", after(reset(two), twoHub, func(f *fabriccore.CloneFacts) { f.HubStands = true }),
			read(fabriccore.PhaseOrigin, fabriccore.FieldCloneProbe)},
		{"AResetThenReadsTheSubpath", after(reset(two), twoRead, func(f *fabriccore.CloneFacts) { f.HubStands, f.SubpathExplicit = true, true }),
			read(fabriccore.PhaseOrigin, fabriccore.FieldCloneSubpath)},
		{"ResetsThenMakes", after(reset(one), oneRead, func(f *fabriccore.CloneFacts) { f.HubStands = true }),
			list(hubReset(reset(one)), create(reset(one)), cloneDerived)},
		{"FailedReset", after(reset(two), twoRead, nil, ranActions(true, hubReset(reset(two)))...), done},
		{"FailedCreate", after(two, twoRead, nil, ranActions(true, create(two))...), done},

		{"Makes", after(two, twoRead, nil), list(create(two), cloneCode)},
		{"MakesTheStores", after(two, code, nil, ranActions(false, made...)...), list(stores...)},
		{"MakesASeedsStores", after(seed, seedCode, nil, ranActions(false, made...)...),
			list(initRecords, primaryOne, board(fabriclayout.OneRepositoryBoardBranch), excludes, scratch)},
		{"CreatesTheAnchorAndRecords", after(two, anchored, fresh, ranActions(false, through...)...), list(records...)},
		{"AdoptsTheAnchor", after(two, anchored, func(f *fabriccore.CloneFacts) { f.AnchorMarked, f.RecordedAnchor = true, "." },
			ranActions(false, through...)...), read(fabriccore.PhasePreLock, fabriccore.FieldClonePrime)},
		{"Cloned", after(two, primed, fresh, allDone...), done},

		{"FailedCodeClone", after(two, twoRead, nil, ranActions(true, made...)...), teardown},
		{"ToreDown", after(two, code, func(f *fabriccore.CloneFacts) { f.UncheckedOutErr = failure },
			ranActions(false, create(two), cloneCode, teardown.Actions[0])...), done},
	})

	// A stop ahead of the hub makes nothing,
	// and a stop once the hub stands tears it down.
	discard := two
	discard.DiscardWork = true
	unnamed := seed
	unnamed.Shortname = ""
	stops := []struct {
		name     string
		snapshot fabriccore.Snapshot
		// want is a part of the stop's text, "failed" for an error a read kept.
		want string
	}{
		{"IntoAFile", after(two, args, func(f *fabriccore.CloneFacts) { f.DirErr = fabriccore.CloneDirectoryRefusal("/into", nil, false) }),
			"/into, where the hub is created, is not a directory"},
		{"NoRecordsURL", after(fabriclayout.CloneOptions{}, args, nil), "the records repository's URL is required"},
		{"DiscardWorkWithoutReset", after(discard, args, nil), "--discard-work only widens --reset"},
		{"SingleRepoWithoutShortname", after(unnamed, args, nil), "needs the repo's shortname"},
		{"UnusableSubpath", after(two, args, func(f *fabriccore.CloneFacts) { f.SubpathErr = failure }), "failed"},
		{"InvalidShortname", after(seed, args, func(f *fabriccore.CloneFacts) { f.ShortnameErr = failure }), "failed"},
		{"ShortnameOfAnotherHub", after(seed, append(layout[:2:2], fabriccore.FieldCloneHub), func(f *fabriccore.CloneFacts) {
			f.OtherHubs = []fabriccore.NamedHub{{Path: "/other/hub", Shortname: "ot"}, {Path: "/into/taken", Shortname: "lx"}}
		}), `the shortname "lx" is taken on this machine by /into/taken; way forward: pass another --shortname`},
		{"LayoutRefused", after(one, layout, func(f *fabriccore.CloneFacts) { f.LayoutErr = failure }), "failed"},
		{"UnderivableName", after(two, twoHub, func(f *fabriccore.CloneFacts) { f.Name = "" }), "could not derive repo name"},
		{"WholeHubStands", after(two, twoHub, func(f *fabriccore.CloneFacts) {
			f.HubStands, f.HubCompleted, f.MoveAside = true, true, "move it"
		}), "is whole; way forward: work in it, or move it"},
		{"HalfBuiltHubStands", after(two, twoHub, func(f *fabriccore.CloneFacts) { f.HubStands = true }),
			"way forward: replace it with `lym fabric clone records-url code-url --into /into --reset`"},
		{"UnrecognizedHubStands", after(two, twoHub, func(f *fabriccore.CloneFacts) {
			f.HubStands, f.MoveAside, f.HubWork = true, "move it", fabriccore.HubWork{Unrecognized: true}
		}), "holds neither a board nor a records checkout; way forward: move it"},
		{"HubWithWorkStands", after(two, twoHub, func(f *fabriccore.CloneFacts) {
			f.HubStands, f.MoveAside, f.HubWork = true, "move it", fabriccore.HubWork{InUse: []string{"a pair"}}
		}), "holds work origin lacks: a pair; way forward: land or remove that work, or move it"},
		{"ResetTargetRefused", after(reset(two), twoHub, func(f *fabriccore.CloneFacts) { f.HubStands, f.HubErr = true, failure }), "failed"},
		{"ProbeFailed", after(two, twoRead, func(f *fabriccore.CloneFacts) { f.ProbeErr = failure }), "failed"},
		{"BindingRefused", after(two, twoRead, func(f *fabriccore.CloneFacts) { f.BindingErr = failure }), "failed"},
		{"DifferingShortname", after(two, twoRead, func(f *fabriccore.CloneFacts) { f.Options.Shortname = "other" }),
			`recorded shortname is "lx", not "other"`},
		{"BootstrapGuard", after(two, twoRead, func(f *fabriccore.CloneFacts) { f.WriteBinding, f.LooksLikeRecords = true, false }),
			"when the order is right, as for a new records repository created with a README, add --force-bootstrap"},
		{"SubpathRefusedBeforeAReset", after(reset(two), append(twoRead[:3:3], fabriccore.FieldCloneSubpath), func(f *fabriccore.CloneFacts) {
			f.HubStands, f.SubpathExplicit, f.SubpathBeforeErr = true, true, failure
		}), "failed"},

		{"UncheckedOutCode", after(two, code, func(f *fabriccore.CloneFacts) {
			f.UncheckedOutErr = fabriccore.UncheckedOutWarpCloneRefusal(false, []string{"origin/trunk"}, "code-url")
		}, ranActions(false, made...)...), "code-url cloned with nothing checked out"},
		{"OtherAnchorRecorded", after(two, anchored, func(f *fabriccore.CloneFacts) {
			f.AnchorMarked, f.RecordedAnchor, f.Subpath, f.SubpathExplicit = true, "back", "front", true
		}, ranActions(false, through...)...), `does not match the recorded anchor "back"`},
		{"StaleMarker", after(two, anchored, func(f *fabriccore.CloneFacts) { f.StaleAnchor = true }, ranActions(false, through...)...),
			"found stale .old-marker marker"},
		{"SubpathMissing", after(two, anchored, func(f *fabriccore.CloneFacts) { f.SubpathIsDir = false }, ranActions(false, through...)...),
			"does not exist as a directory"},
		{"FailedPrime", after(two, primed, func(f *fabriccore.CloneFacts) { fresh(f); f.PrimeErr = failure }, allDone...), "failed"},
	}
	for _, tt := range stops {
		t.Run("Stop"+tt.name, func(t *testing.T) {
			t.Parallel()
			stop := fabriccore.CloneVerdict(tt.snapshot).Err
			if stop == nil || !strings.Contains(stop.Error(), tt.want) {
				t.Fatalf("CloneVerdict().Err = %v; want it to contain %q", stop, tt.want)
			}
			want := done
			var refusal *fabriccore.Refusal
			switch {
			case len(tt.snapshot.Outcomes) > 0:
				want = teardown
			case errors.As(stop, &refusal):
				want = fabriccore.Answer{Refusal: refusal}
			}
			if got := fabriccore.CloneRule(tt.snapshot); !reflect.DeepEqual(got, want) {
				t.Errorf("CloneRule() = %+v; want %+v", got, want)
			}
		})
	}

	t.Run("VerdictMarksASeedAndWarnsOfARecordedShortnameAnotherHubHas", func(t *testing.T) {
		t.Parallel()
		snapshot := after(seed, append(seedCode[:4:4], fabriccore.FieldCloneAnchor, fabriccore.FieldClonePrime), func(f *fabriccore.CloneFacts) {
			f.ShortnameFound, f.RecordedShortname, f.Binding = false, "", ""
			f.OriginHeads = map[string]string{fabriclayout.RecordsBranchName("trunk"): "tip"}
		})
		want := fabriccore.CloneOutcome{
			Anchor: ".", WarpURL: "code-url", BindingRecorded: true, Shortname: "lx", ShortnameRecorded: true,
			Seeded: true, PrimeRecordsBranch: fabriclayout.RecordsBranchName("trunk"), ObservedTip: "tip",
		}
		if got := fabriccore.CloneVerdict(snapshot); got != want {
			t.Errorf("CloneVerdict() = %+v; want %+v", got, want)
		}

		shared := fabriccore.CloneVerdict(after(two, primed, func(f *fabriccore.CloneFacts) {
			f.OtherHubs = []fabriccore.NamedHub{{Path: "/other/hub", Shortname: "lx"}}
		}, allDone...))
		if shared.Err != nil || shared.Shortname != "lx" || !strings.Contains(shared.Warning, "/other/hub") {
			t.Errorf("CloneVerdict() of a shared recorded shortname = %+v; want lx with a warning that names /other/hub", shared)
		}
	})
}
