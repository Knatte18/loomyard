// landingreads_test.go tests the landing reads over a branch's commits and the decision of a move onto a landing tip.

package fabriccore_test

import (
	"errors"
	"maps"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func landing(sha, run string) fabriccore.LogCommit {
	return fabriccore.LogCommit{SHA: sha, Message: "land " + run + "\n\nLym-Landing: " + run}
}

func plain(sha string) fabriccore.LogCommit {
	return fabriccore.LogCommit{SHA: sha, Message: "a hand commit"}
}

func TestLandingsByRun(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		commits []fabriccore.LogCommit
		want    map[string]string
	}{
		{"NoCommitsListNone", nil, map[string]string{}},
		{"APlainCommitIsLeftOut", []fabriccore.LogCommit{plain("c3"), landing("c2", "run-a"), plain("c1")}, map[string]string{"run-a": "c2"}},
		{"ARunNamedTwiceKeepsItsNewest", []fabriccore.LogCommit{landing("c3", "run-a"), landing("c2", "run-b"), landing("c1", "run-a")},
			map[string]string{"run-a": "c3", "run-b": "c2"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.LandingsByRun(tt.commits); !maps.Equal(got, tt.want) {
				t.Errorf("LandingsByRun() = %v; want %v", got, tt.want)
			}
		})
	}
}

func TestNewestLandingOf(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	commits := []fabriccore.LogCommit{plain("c4"), landing("c3", "run-a"), landing("c2", "run-b"), landing("c1", "run-a")}
	tests := []struct {
		name      string
		slug      string
		want      string
		wantFound bool
	}{
		{"TheNewestOfTwoWins", "run-a", "c3", true},
		{"ASingleLandingIsFound", "run-b", "c2", true},
		{"ASlugNoTrailerNamesIsNotFound", "run-c", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, found := fabriccore.NewestLandingOf(commits, tt.slug)
			if got != tt.want || found != tt.wantFound {
				t.Errorf("NewestLandingOf(%s) = %q, %v; want %q, %v", tt.slug, got, found, tt.want, tt.wantFound)
			}
		})
	}
}

func TestOtherRunLandings(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		commits []fabriccore.LogCommit
		want    []string
	}{
		{"NoCommitsListNone", nil, nil},
		{"TheRunsOwnLandingIsLeftOut", []fabriccore.LogCommit{landing("c2", "run-a"), plain("c1")}, nil},
		{"OtherRunsLandingsKeepTheirOrder", []fabriccore.LogCommit{landing("c4", "run-b"), plain("c3"), landing("c2", "run-a"), landing("c1", "run-c")},
			[]string{"c4", "c1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.OtherRunLandings(tt.commits, "run-a"); !slices.Equal(got, tt.want) {
				t.Errorf("OtherRunLandings(run-a) = %v; want %v", got, tt.want)
			}
		})
	}
}

func TestOnlyTips(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		commits []fabriccore.LogCommit
		tips    []string
		want    bool
	}{
		{"NoCommitsAreLevel", nil, []string{"c1"}, true},
		{"OneOwedTip", []fabriccore.LogCommit{landing("c1", "run-a")}, []string{"c1"}, true},
		{"AllCommitsAreTips", []fabriccore.LogCommit{landing("c2", "run-b"), landing("c1", "run-a")}, []string{"c1", "c2"}, true},
		{"AnUnrecordedCommitBreaksIt", []fabriccore.LogCommit{landing("c3", "run-b"), plain("c2"), landing("c1", "run-a")},
			[]string{"c1", "c3"}, false},
		{"NoTipsAndACommit", []fabriccore.LogCommit{plain("c1")}, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.OnlyTips(tt.commits, tt.tips); got != tt.want {
				t.Errorf("OnlyTips(%v, %v) = %v; want %v", tt.commits, tt.tips, got, tt.want)
			}
		})
	}
}

func TestLandingShortSHAsByRun(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	commits := []fabriccore.LogCommit{
		landing("dddddddd", "dep-b"), landing("cccccccc", "dep-a"), plain("bbbbbbbb"), landing("aaaaaaaa", "dep-a"),
	}
	got := fabriccore.LandingShortSHAsByRun(commits, 3)
	want := map[string][]string{"dep-a": {"ccc", "aaa"}, "dep-b": {"ddd"}}
	if !maps.EqualFunc(got, want, slices.Equal) {
		t.Errorf("LandingShortSHAsByRun() = %v; want %v", got, want)
	}
	if none := fabriccore.LandingShortSHAsByRun([]fabriccore.LogCommit{plain("bbbbbbbb")}, 3); len(none) != 0 {
		t.Errorf("LandingShortSHAsByRun(plain commit) = %v; want none", none)
	}
}

func TestDecideCodeMove(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	errUnasked := errors.New("probe asked too early")
	errProbe := errors.New("probe failed")
	answer := func(value bool) func() (bool, error) { return func() (bool, error) { return value, nil } }
	unasked := func() (bool, error) { return false, errUnasked }
	failing := func() (bool, error) { return false, errProbe }

	tests := []struct {
		name    string
		probes  fabriccore.CodeMoveProbes
		want    fabriccore.CodeMoveKind
		wantErr error
	}{
		{"HeadAtBaseFastForwards", fabriccore.CodeMoveProbes{HeadAtBase: answer(true), Dirty: answer(false), TipDescendsFromBase: answer(true)},
			fabriccore.CodeMoveFastForwards, nil},
		{"HeadPastBaseStaysBeforeDirtIsAsked", fabriccore.CodeMoveProbes{HeadAtBase: answer(false), Dirty: unasked, TipDescendsFromBase: unasked},
			fabriccore.CodeMoveStays, nil},
		{"ADetachedHeadIsRefusedWithoutAskingTheHead", fabriccore.CodeMoveProbes{Detached: true, HeadAtBase: unasked, Dirty: answer(false), TipDescendsFromBase: unasked},
			fabriccore.CodeMoveRefused, nil},
		{"DirtIsRefusedBeforeDescentIsAsked", fabriccore.CodeMoveProbes{HeadAtBase: answer(true), Dirty: answer(true), TipDescendsFromBase: unasked},
			fabriccore.CodeMoveRefused, nil},
		{"ATipNotDescendingFromBaseFails", fabriccore.CodeMoveProbes{HeadAtBase: answer(true), Dirty: answer(false), TipDescendsFromBase: answer(false)},
			fabriccore.CodeMoveNotDescending, nil},
		{"AFailedHeadProbeIsReturned", fabriccore.CodeMoveProbes{HeadAtBase: failing, Dirty: unasked, TipDescendsFromBase: unasked},
			fabriccore.CodeMoveStays, errProbe},
		{"AFailedDirtProbeIsReturned", fabriccore.CodeMoveProbes{HeadAtBase: answer(true), Dirty: failing, TipDescendsFromBase: unasked},
			fabriccore.CodeMoveStays, errProbe},
		{"AFailedDescentProbeIsReturned", fabriccore.CodeMoveProbes{HeadAtBase: answer(true), Dirty: answer(false), TipDescendsFromBase: failing},
			fabriccore.CodeMoveStays, errProbe},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := fabriccore.DecideCodeMove(tt.probes)
			if got != tt.want || !errors.Is(err, tt.wantErr) {
				t.Errorf("DecideCodeMove() = %v, %v; want %v, %v", got, err, tt.want, tt.wantErr)
			}
		})
	}
}
