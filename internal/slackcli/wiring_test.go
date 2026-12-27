// wiring_test.go covers the production seams of wiring.go that read a real hub on disk.

package slackcli

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestReceiverPaused(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	pairSlug := hubforge.TemplatePairSlug
	hub := hubforge.CopyHub(t, hubforge.Shape{Anchor: ".", Pairs: []string{pairSlug}})
	prime, err := lymcwd.ResolveWorktree(hub.PrimeWorktree())
	if err != nil {
		t.Fatalf("ResolveWorktree(%q) = %v", hub.PrimeWorktree(), err)
	}
	geometry, err := hubgeom.PauseGeometry(prime)
	if err != nil {
		t.Fatalf("PauseGeometry() = %v", err)
	}
	_, err = pauserecord.Update(geometry.RecordPath, time.Now(), func(record *pauserecord.Record) error {
		record.Live = []pauserecord.Entry{{Scope: pairSlug, PausedAt: time.Now().Add(-time.Minute)}}
		return nil
	})
	if err != nil {
		t.Fatalf("Update() = %v", err)
	}

	tests := []struct {
		name     string
		receiver string
		want     bool
	}{
		{"HubOrchReadsThePrimesPauseAndIsNotCoveredByAPairEntry", "ly:orch", false},
		{"BeamOrchReadsItsOwnWorktreesPauseAndIsCoveredByItsPairEntry", "ly:" + pairSlug + ":orch", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := receiverPaused(hub.Path, prime, tt.receiver)
			if err != nil || got != tt.want {
				t.Errorf("receiverPaused(%q) = (%v, %v); want (%v, nil)", tt.receiver, got, err, tt.want)
			}
		})
	}
}

func TestWorktreeOrch(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	pairSlug := hubforge.TemplatePairSlug
	hub := hubforge.CopyHub(t, hubforge.Shape{Anchor: ".", Pairs: []string{pairSlug}})
	prime, err := lymcwd.ResolveWorktree(hub.PrimeWorktree())
	if err != nil {
		t.Fatalf("ResolveWorktree(%q) = %v", hub.PrimeWorktree(), err)
	}

	const beamSlug = "beam-one"
	hubforge.AddPairWith(t, hub, beamSlug, fabricengine.AddOptions{Beam: true})

	tests := []struct {
		name     string
		worktree string
		want     string
	}{
		{"PrimeGetsTheHubsOrch", prime.WorktreeName, "ly:orch"},
		{"ListedBeamGetsItsOrch", beamSlug, "ly:" + beamSlug + ":orch"},
		{"PairThatIsNoBeamGetsNone", pairSlug, ""},
		{"UnlistedWorktreeGetsNone", "unlisted-worktree", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			location := *prime
			location.WorktreeName = tt.worktree
			got, err := worktreeOrch(&location, prime.WorktreeName, prime, "ly")
			if err != nil || got != tt.want {
				t.Errorf("worktreeOrch(%q) = (%q, %v); want (%q, nil)", tt.worktree, got, err, tt.want)
			}
		})
	}
}

func TestBeamsFollowTheBoardsProjectLinksAndAGoalKeepsTheAway(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const outer, inner = "outer-beam", "inner-beam"
	hub := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	for _, slug := range []string{outer, inner} {
		hubforge.AddPairWith(t, hub, slug, fabricengine.AddOptions{Beam: true})
	}
	// Only the inner beam's goal is approved, at level, and it stands two projects below the outer beam.
	writeBoard := func(level string) {
		t.Helper()
		board := `{"version":1,"entries":[` +
			`{"id":0,"slug":"` + outer + `","title":"Outer","kind":"project","labels":["bug"],"beam":true},` +
			`{"id":1,"slug":"grouping","title":"Grouping","kind":"project","labels":["bug"],"project":"` + outer + `"},` +
			`{"id":2,"slug":"` + inner + `","title":"Inner","kind":"project","labels":["bug"],"beam":true,"project":"grouping",` +
			`"body":"## Goal\n\nShip it.\n\n## Checks\n\n- M1 must\n  - run: make\n  - expect: exit code 0\n",` +
			`"budget":{"hours":1000000,"runs":1,"evaluations":1},"goal_approved":"2026-11-05T12:00:00Z","goal_level":"` + level + `"}]}`
		if err := os.WriteFile(filepath.Join(hub.BoardDir(), "board.json"), []byte(board), 0o644); err != nil {
			t.Fatalf("write board.json: %v", err)
		}
	}
	writeBoard("full auto")
	geom, err := hubgeom.SlackGeometry(hub.Path)
	if err != nil {
		t.Fatalf("SlackGeometry(%q) = %v", hub.Path, err)
	}
	above, err := geom.Away.Above()
	if err != nil {
		t.Fatalf("Above() = %v", err)
	}
	const hubOrch = hubforge.TestShortname + ":orch"
	const outerOrch, innerOrch = hubforge.TestShortname + ":" + outer + ":orch", hubforge.TestShortname + ":" + inner + ":orch"
	if diff := cmp.Diff(map[string]string{outerOrch: hubOrch, innerOrch: outerOrch}, above); diff != "" {
		t.Errorf("Above() mismatch (-want +got):\n%s", diff)
	}

	setAuto := func(slug, level string) {
		t.Helper()
		path := configengine.ConfigFile(hub.PairCodeWorktree(slug), "beam")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll = %v", err)
		}
		if err := os.WriteFile(path, []byte("autonomy: "+level+"\n"), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	for _, step := range []struct {
		orch, slug, auto, level string
		want                    bool
	}{
		{innerOrch, inner, "on", "full auto", true},
		{innerOrch, inner, "off", "full auto", false},
		{innerOrch, inner, "on", "auto", false},
		{outerOrch, outer, "on", "full auto", false},
	} {
		writeBoard(step.level)
		setAuto(step.slug, step.auto)
		if got, err := goalKeepsAway(hub.Path, step.orch); err != nil || got != step.want {
			t.Errorf("goalKeepsAway(%s) with auto %s at %s = %v, %v; want %v", step.orch, step.auto, step.level, got, err, step.want)
		}
	}
}

func TestOrchProject(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	hub := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	board, err := boardengine.OpenHub(hub.Path)
	if err != nil {
		t.Fatalf("OpenHub(%q) = %v", hub.Path, err)
	}
	const projectSlug = "adopt-takeover"
	project, err := board.UpsertTask(map[string]any{"slug": projectSlug, "kind": "project", "title": "Adopt takeover", "brief": "Groups the work.", "labels": []string{"bug"}})
	if err != nil {
		t.Fatalf("UpsertTask() = %v", err)
	}
	unreadableHub := t.TempDir()
	if err := os.MkdirAll(fabriclayout.BoardDir(unreadableHub), 0o700); err != nil {
		t.Fatalf("MkdirAll = %v", err)
	}
	if err := os.WriteFile(filepath.Join(fabriclayout.BoardDir(unreadableHub), "board.json"), []byte("{"), 0o600); err != nil {
		t.Fatalf("WriteFile = %v", err)
	}

	tests := []struct {
		name       string
		hubPath    string
		slug       string
		wantHandle string
		wantName   string
		wantErr    bool
	}{
		{"HubOrchRunsTheRootProject", hub.Path, "", "P0", "root", false},
		{"BeamRunsItsProjectEntry", hub.Path, projectSlug, project.Handle, projectSlug, false},
		{"BeamWithNoProjectEntryHasNoHandleAndKeepsItsSlug", hub.Path, "other", "", "other", false},
		{"UnreadableBoardIsAnError", unreadableHub, projectSlug, "", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			handle, name, err := orchProject(tt.hubPath, tt.slug)
			if (err != nil) != tt.wantErr || handle != tt.wantHandle || name != tt.wantName {
				t.Errorf("orchProject(%q) = (%q, %q, %v); want (%q, %q, error %v)", tt.slug, handle, name, err, tt.wantHandle, tt.wantName, tt.wantErr)
			}
		})
	}
}
