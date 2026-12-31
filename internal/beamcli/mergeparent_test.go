// mergeparent_test.go drives the merge-parent sequence over a fake hub.
// It covers the entries that are not a beam and a beam with no parent branch or an open merge task.
// It covers a beam another machine owns, a beam flagged ready and a beam whose run is away from Beam-Await.
// It also covers the darn task, filed under the first slug no board entry, run or branch holds.
// Its Code-Review perch is on for a conflicting merge and off for any other.

package beamcli

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/pawlengine"
	"github.com/Knatte18/loomyard/internal/reviewbudget"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"gopkg.in/yaml.v3"
)

func TestMergeParent(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	done := boardengine.StatusDone
	longBeam := strings.Repeat("x", boardengine.MaxSlugLength-2)
	perchOff := map[string]any{"max_bounces": 0}
	// awaitingBeam sets the world up with a beam of slug that can take a merge task.
	awaitingBeam := func(slug string) func(w *landWorld) {
		return func(w *landWorld) {
			w.owners.Entries[slug] = boardengine.OwnerEntry{IsProject: true, Beam: true, Owner: here}
			w.pairs[slug] = true
			w.origins[slug] = fabriclayout.Origin{Beam: true, ParentBranch: "main"}
			w.children[slug] = shedengine.Status{State: shedengine.StateRunning, CurrentProducer: pawlengine.NameBeamAwait}
		}
	}
	tests := []struct {
		name  string
		slug  string
		setup func(w *landWorld)
		// wantErr is empty for a filing, else every substring the refusal names.
		wantErr []string
		// wantTask is the filed task's slug, and wantCode the Code-Review caps its run settings carry.
		wantTask string
		wantCode map[string]any
	}{
		{name: "TaskRefusedNamingItsOwnLanding", slug: "task1", wantErr: []string{"lym beam merge-parent:", "lym batten run task1"}},
		{name: "GroupingProjectRefusedNamingCreate", slug: "group", wantErr: []string{"grouping project", "lym beam create group"}},
		{name: "DoneBeamRefused", slug: "landed", wantErr: []string{"already landed"}},
		{
			name: "BeamOwnedElsewhereRefusedNamingAdopt", slug: "b",
			setup: func(w *landWorld) {
				w.owners.Entries["b"] = boardengine.OwnerEntry{IsProject: true, Beam: true, Owner: there}
			},
			wantErr: []string{"lym beam merge-parent:", "owned by machine there", "lym adopt b"},
		},
		{
			name: "ReadyBeamRefusedNamingStatus", slug: "b",
			setup:   func(w *landWorld) { w.ready["b"] = true },
			wantErr: []string{"lym beam merge-parent:", "flagged ready", "lym batten status b"},
		},
		{
			name: "RunAwayFromBeamAwaitRefusedNamingStatus", slug: "b",
			setup: func(w *landWorld) {
				w.children["b"] = shedengine.Status{State: shedengine.StateRunning, CurrentProducer: "Finalize"}
			},
			wantErr: []string{"Finalize", pawlengine.NameBeamAwait, "lym batten status b"},
		},
		{
			name: "BeamWithNoParentBranchRefusedNamingReconcile", slug: "b",
			setup:   func(w *landWorld) { w.origins["b"] = fabriclayout.Origin{Beam: true} },
			wantErr: []string{"names no parent branch", "lym fabric reconcile"},
		},
		{
			name: "OpenMergeTaskRefused", slug: "b",
			setup: func(w *landWorld) {
				w.tasks = append(w.tasks, boardengine.Task{Slug: "b-merge-in-2", Kind: boardengine.KindTask, Project: "b"})
			},
			wantErr: []string{"b-merge-in-2 stands open", "lym batten cancel b-merge-in-2 --remove"},
		},
		{
			name: "UnreadableConflictRefused", slug: "b",
			setup:   func(w *landWorld) { w.parentConflictsErr = errors.New("the fetch failed") },
			wantErr: []string{"read whether the beam conflicts with its parent", "the fetch failed", "lym beam merge-parent b"},
		},
		{
			name: "CleanMergeTurnsThePerchOffWhateverTheHubBudget", slug: "b",
			setup:    func(w *landWorld) { w.caps = reviewbudget.Caps{Soft: 3, Hard: 5} },
			wantTask: "b-merge-in", wantCode: perchOff,
		},
		{
			name: "ConflictTurnsAnOffPerchOnForOneRound", slug: "b",
			setup:    func(w *landWorld) { w.parentConflicts = true },
			wantTask: "b-merge-in", wantCode: map[string]any{"max_bounces": 1, "hard_max_bounces": 2},
		},
		{
			name: "ConflictKeepsTheHubBudget", slug: "b",
			setup: func(w *landWorld) {
				w.parentConflicts = true
				w.caps = reviewbudget.Caps{Soft: 3, Hard: 5}
			},
			wantTask: "b-merge-in", wantCode: map[string]any{"max_bounces": 3, "hard_max_bounces": 5},
		},
		{
			name: "DoneMergeTaskTakesTheNextNumber", slug: "b",
			setup: func(w *landWorld) {
				w.tasks = append(w.tasks, boardengine.Task{Slug: "b-merge-in", Kind: boardengine.KindTask, Project: "b", Status: &done})
			},
			wantTask: "b-merge-in-2", wantCode: perchOff,
		},
		{
			name: "CompletedRunAndLeftoverBranchSkipped", slug: "b",
			setup:    func(w *landWorld) { w.held = []string{"b-merge-in", "b-merge-in-2"} },
			wantTask: "b-merge-in-3", wantCode: perchOff,
		},
		{
			name: "UnreadableHeldSlugsRefused", slug: "b",
			setup:   func(w *landWorld) { w.heldErr = errors.New("git refs unreadable") },
			wantErr: []string{"list the slugs the run directories and task branches hold", "git refs unreadable", "lym beam merge-parent b"},
		},
		{
			name: "LongBeamSlugCutToTheBoardsLength", slug: longBeam,
			setup:    awaitingBeam(longBeam),
			wantTask: longBeam[:boardengine.MaxSlugLength-len(fabriclayout.MergeTaskSuffix)] + fabriclayout.MergeTaskSuffix, wantCode: perchOff,
		},
		{
			name: "BeamSlugStoredUnderAnOlderRuleTakesASlugABranchCanName", slug: "blåbær",
			setup:    awaitingBeam("blåbær"),
			wantTask: "bl-b-r-merge-in", wantCode: perchOff,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w := newLandWorld()
			w.ready["b"] = false
			if tt.setup != nil {
				tt.setup(w)
			}

			got, err := mergeParent(w.deps(), tt.slug)

			if len(tt.wantErr) > 0 {
				if err == nil {
					t.Fatalf("mergeParent(%q) = %v, nil; want a refusal naming %v", tt.slug, got, tt.wantErr)
				}
				for _, want := range tt.wantErr {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("mergeParent(%q) error = %q; want it to name %q", tt.slug, err.Error(), want)
					}
				}
				if len(w.filed) != 0 {
					t.Errorf("mergeParent(%q) filed %v; want nothing filed on a refusal", tt.slug, w.filed)
				}
				return
			}
			if err != nil {
				t.Fatalf("mergeParent(%q) = %v; want the merge task filed", tt.slug, err)
			}
			if len(w.filed) != 1 {
				t.Fatalf("mergeParent(%q) filed %d tasks; want 1", tt.slug, len(w.filed))
			}
			fields := w.filed[0]
			if len(tt.wantTask) > boardengine.MaxSlugLength {
				t.Fatalf("want slug %q is longer than the board's slug length", tt.wantTask)
			}
			wantSettings := map[string]any{"loom": map[string]any{"code": tt.wantCode}}
			// The filed run settings must load as a loom document.
			documents, err := configreg.PrepareRunSettings(fields["run_settings"].(map[string]any))
			if err != nil {
				t.Fatalf("PrepareRunSettings(%v) = _, %v; want the filed run settings admitted", fields["run_settings"], err)
			}
			var loom map[string]any
			if err := yaml.Unmarshal(documents["loom"], &loom); err != nil || !reflect.DeepEqual(loom["code"], tt.wantCode) {
				t.Errorf("loom document %q: code = %v, %v; want %v", documents["loom"], loom["code"], err, tt.wantCode)
			}
			if fields["slug"] != tt.wantTask || fields["kind"] != boardengine.KindTask || fields["project"] != tt.slug || fields["recipe"] != "darn" || !reflect.DeepEqual(fields["run_settings"], wantSettings) {
				t.Errorf("mergeParent(%q) filed %v; want slug %q, a darn task in project %q with run settings %v", tt.slug, fields, tt.wantTask, tt.slug, wantSettings)
			}
			if _, set := fields["pull_request"]; set {
				t.Errorf("mergeParent(%q) filed the board field pull_request = %v; want it in run_settings alone", tt.slug, fields["pull_request"])
			}
			if want := []string{"enhancement", "reed"}; tt.slug == "b" && !reflect.DeepEqual(fields["labels"], want) {
				t.Errorf("mergeParent(%q) labels = %v; want the beam's %v", tt.slug, fields["labels"], want)
			}
			reviewed := w.parentConflicts
			body, _ := fields["body"].(string)
			if !strings.Contains(body, "lym fabric merge-in main") || strings.Contains(body, "reviews the merge alone") != reviewed {
				t.Errorf("mergeParent(%q) body = %q; want it to name `lym fabric merge-in main`, and the perch's review of the merge alone only when it conflicts", tt.slug, body)
			}
			if got["task"] != tt.wantTask || got["parent_branch"] != "main" || got["code_review"] != reviewed || !strings.Contains(got["way_forward"].(string), "lym batten status "+tt.wantTask) {
				t.Errorf("mergeParent(%q) = %v; want task %q, parent_branch main, code_review %t and a way forward naming its batten status", tt.slug, got, tt.wantTask, reviewed)
			}
		})
	}
}
