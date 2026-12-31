// create_test.go drives the create sequence over fake deps.
// It covers each refusal with its text and a fresh create, which runs its steps in order with the run start last.
// A re-run finishes only the steps whose result is not yet there.

package beamcli

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	here      = "here"
	there     = "there"
	primeName = "prime"
)

// createWorld is the fake hub every createDeps seam reads and writes, and the log of the calls that changed it.
type createWorld struct {
	owners boardengine.Owners
	// beams names the parent beam each slug's entry belongs to.
	beams    map[string]string
	parents  map[string]string
	pairs    map[string]bool
	onOrigin map[string]bool
	// lost names, per slug, the machine whose owner write wins over this one's.
	lost map[string]string
	// primeWinner is the machine whose root claim wins over this one's, empty when this machine's claim stands.
	primeWinner string
	acting      string
	// runs holds the state of each slug's batten run;
	// a slug with no entry has no status file.
	runs map[string]shedengine.State
	// motifRuns holds each slug whose done batten run ran the motif recipe.
	motifRuns map[string]bool
	// envelope is what the first pass answers,
	// and startErr what its start fails with.
	envelope map[string]any
	startErr error
	// startAnchors is the anchor of each run start.
	startAnchors []string
	// orchDown names each beam that is up with its orch down,
	// and orchErr is what the orch read fails with.
	orchDown map[string]bool
	orchErr  error
	calls    []string
}

// newCreateWorld returns a hub owned by here with a grouping project, a beam project owned by there,
// a task, a note, a done project and a project whose slug names no agent, acted on from the prime.
func newCreateWorld() *createWorld {
	return &createWorld{
		owners: boardengine.Owners{Prime: here, Entries: map[string]boardengine.OwnerEntry{
			"group":  {IsProject: true},
			"theirs": {IsProject: true, Beam: true, Owner: there},
			"outer":  {IsProject: true, Beam: true, Owner: here},
			"task1":  {IsTask: true},
			"note1":  {},
			"old":    {IsProject: true, Done: true},
			"404-x":  {IsProject: true},
		}},
		beams:     map[string]string{},
		parents:   map[string]string{},
		pairs:     map[string]bool{},
		onOrigin:  map[string]bool{},
		runs:      map[string]shedengine.State{},
		motifRuns: map[string]bool{},
		orchDown:  map[string]bool{},
		acting:    primeName,
		envelope:  map[string]any{"ok": true, "pid": float64(4242)},
	}
}

// deps returns create seams that read and write the world.
func (w *createWorld) deps() createDeps {
	return createDeps{
		Verb:        createVerb,
		Acting:      w.acting,
		PrimeName:   primeName,
		Machine:     func() (string, error) { return here, nil },
		ReadOwners:  func() (boardengine.Owners, error) { return w.owners, nil },
		ParentOf:    func(slug string) (string, error) { return w.parents[slug], nil },
		ParentBeam:  func(slug string) (string, error) { return w.beams[slug], nil },
		PairPresent: func(slug string) bool { return w.pairs[slug] },
		BranchOnOrigin: func(slug string) (bool, error) {
			return w.onOrigin[slug], nil
		},
		SetOwners: func(req boardengine.OwnerRequest) (boardengine.OwnerWrite, error) {
			if req.Prime {
				w.calls = append(w.calls, "root")
				if w.primeWinner != "" {
					w.owners.Prime = w.primeWinner
					return boardengine.OwnerWrite{Lost: map[string]string{boardengine.OwnerWritePrime: w.primeWinner}}, nil
				}
				w.owners.Prime = req.Machine
				return boardengine.OwnerWrite{Recorded: []string{boardengine.OwnerWritePrime}}, nil
			}
			w.calls = append(w.calls, "owner")
			slug := req.Slugs[0]
			if owner, lost := w.lost[slug]; lost {
				return boardengine.OwnerWrite{Lost: map[string]string{slug: owner}}, nil
			}
			if req.BeamColor == nil {
				return boardengine.OwnerWrite{}, errors.New("the beam owner write carries no colour picker")
			}
			entry := w.owners.Entries[slug]
			if !entry.Beam || req.SelfDriven {
				entry.RootDriven = req.RootDriven
			}
			entry.Beam = req.Beam
			if !entry.RootDriven {
				entry.Owner = req.Machine
			}
			if entry.BeamColor == "" {
				entry.BeamColor = req.BeamColor(nil)
			}
			w.owners.Entries[slug] = entry
			return boardengine.OwnerWrite{Recorded: []string{slug}}, nil
		},
		RunStatus: func(slug string) (shedengine.State, bool, error) {
			state, found := w.runs[slug]
			return state, found, nil
		},
		ClearMotifRun: func(slug string) (bool, error) {
			w.calls = append(w.calls, "clear")
			if !w.motifRuns[slug] {
				return false, nil
			}
			delete(w.runs, slug)
			return true, nil
		},
		StartRun: func(slug, anchor string) (map[string]any, error) {
			w.calls = append(w.calls, "start")
			w.startAnchors = append(w.startAnchors, anchor)
			return w.envelope, w.startErr
		},
		ResolveAccount: func(string) error {
			w.calls = append(w.calls, "account")
			return nil
		},
		OrchDown:     func(slug string) (bool, error) { return w.orchDown[slug], w.orchErr },
		WorktreePath: func(slug string) string { return "/hub/" + slug },
	}
}

func TestCreate(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name   string
		slug   string
		anchor string
		setup  func(w *createWorld)
		// wantErr is empty for a create that finishes, else every substring the refusal names.
		wantErr   []string
		wantCalls []string
		// wantAnchors is the anchor of each run start.
		wantAnchors []string
		// check judges the envelope of a create that finishes.
		check func(t *testing.T, got createResult)
		// wantEntry, when set, is the owner facts the slug holds after the create.
		wantEntry *boardengine.OwnerEntry
	}{
		{
			name:    "CreateFromAnotherWorktreeRefusedNamingTheParentsPath",
			slug:    "group",
			setup:   func(w *createWorld) { w.acting = "elsewhere" },
			wantErr: []string{"/hub/prime", "lym beam create group"},
		},
		{
			name: "NestedBeamFromThePrimeRefusedNamingTheParentBeamsPath",
			slug: "group",
			setup: func(w *createWorld) {
				w.beams["group"] = "outer"
				w.pairs["outer"] = true
			},
			wantErr: []string{"/hub/outer", "lym beam create group"},
		},
		{
			name: "NestedBeamWhoseParentBeamHasNoPairHereNamesItsCreate",
			slug: "group",
			setup: func(w *createWorld) {
				w.beams["group"] = "outer"
			},
			wantErr: []string{"outer", "lym beam create outer", "lym beam create group"},
		},
		{
			name: "NestedBeamWhoseParentBeamHasNoPairHereNamesItsAdoptWhenOnOrigin",
			slug: "group",
			setup: func(w *createWorld) {
				w.beams["group"] = "outer"
				w.onOrigin["outer"] = true
			},
			wantErr: []string{"outer", "lym adopt outer", "lym beam create group"},
		},
		{name: "AbsentEntryRefused", slug: "ghost", wantErr: []string{"lym board upsert", "project"}},
		{name: "NoteRefused", slug: "note1", wantErr: []string{"lym board upsert", "project"}},
		{name: "TaskRefused", slug: "task1", wantErr: []string{"is a task", "lym board upsert", "lym beam create <that slug>"}},
		{name: "DoneProjectRefused", slug: "old", wantErr: []string{"done", "new project entry"}},
		{name: "SlugNoAgentCanTakeRefusedNamingTheRename", slug: "404-x", wantErr: []string{"[a-z][a-z0-9-]*", "lym board rename"}},
		{name: "BeamOwnedElsewhereRefused", slug: "theirs", wantErr: []string{there, "lym beam create theirs", "lym adopt theirs"}},
		{
			name:    "RootOwnedElsewhereRefusedNamingAdoptRoot",
			slug:    "group",
			setup:   func(w *createWorld) { w.owners.Prime = there },
			wantErr: []string{there, "lym adopt root"},
		},
		{
			name: "ParentBeamOwnedElsewhereRefusedNamingItsAdopt",
			slug: "group",
			setup: func(w *createWorld) {
				w.acting = "outer"
				w.beams["group"] = "outer"
				w.parents["group"] = "outer"
				w.pairs["outer"] = true
				w.owners.Entries["outer"] = boardengine.OwnerEntry{IsProject: true, Beam: true, Owner: there}
			},
			wantErr: []string{there, "lym adopt outer"},
		},
		{
			name:        "FreshCreateClaimsTheRootRecordsTheOwnerAndStartsTheRunWithItsAnchor",
			slug:        "group",
			anchor:      "y",
			setup:       func(w *createWorld) { w.owners.Prime = "" },
			wantCalls:   []string{"root", "owner", "account", "start"},
			wantAnchors: []string{"y"},
			check: func(t *testing.T, got createResult) {
				if !got.RootClaimed || !got.OwnerRecorded || !got.RootDriven || !got.RunStarted || got.RunLive || got.FirstPass["pid"] != float64(4242) {
					t.Errorf("create envelope = %+v; want the root claimed, the beam recorded root-driven and the run started with its first pass", got)
				}
				adopt, start := strings.Index(got.WayForward, "`lym adopt group`"), strings.Index(got.WayForward, "`lym beam start group`")
				if adopt < 0 || start < adopt {
					t.Errorf("create way forward = %q; want `lym adopt group` and then `lym beam start group`, which refuses a root-driven beam", got.WayForward)
				}
			},
			wantEntry: &boardengine.OwnerEntry{IsProject: true, Beam: true, RootDriven: true},
		},
		{
			name: "RerunOverARootDrivenBeamSkipsTheOwnerStep",
			slug: "group",
			setup: func(w *createWorld) {
				w.owners.Entries["group"] = boardengine.OwnerEntry{IsProject: true, Beam: true, RootDriven: true, BeamColor: "#7d2d6b"}
			},
			wantCalls:   []string{"account", "start"},
			wantAnchors: []string{""},
		},
		{
			name:        "RootAlreadyClaimedSkipsTheClaim",
			slug:        "group",
			wantCalls:   []string{"owner", "account", "start"},
			wantAnchors: []string{""},
			check: func(t *testing.T, got createResult) {
				if got.RootClaimed {
					t.Errorf("create envelope = %+v; want no root claim over a recorded root owner", got)
				}
			},
		},
		{
			name: "NestedBeamUnderAParentBeamOfThisMachineStartsItsRun",
			slug: "group",
			setup: func(w *createWorld) {
				w.acting = "outer"
				w.beams["group"] = "outer"
				w.parents["group"] = "outer"
				w.pairs["outer"] = true
			},
			wantCalls:   []string{"owner", "account", "start"},
			wantAnchors: []string{""},
		},
		{
			name: "RootClaimWonByAnotherMachineRefusedNamingAdoptRoot",
			slug: "group",
			setup: func(w *createWorld) {
				w.owners.Prime = ""
				w.primeWinner = there
			},
			wantErr:   []string{there, "lym adopt root"},
			wantCalls: []string{"root"},
		},
		{
			name: "OwnerWriteLostToAnotherMachineRefusedNamingAdoptTheBeam",
			slug: "group",
			setup: func(w *createWorld) {
				w.lost = map[string]string{"group": there}
			},
			wantErr:   []string{there, "lym adopt group"},
			wantCalls: []string{"owner"},
		},
		{
			name: "RerunAfterTheOwnerStepSkipsIt",
			slug: "group",
			setup: func(w *createWorld) {
				w.owners.Entries["group"] = boardengine.OwnerEntry{IsProject: true, Beam: true, Owner: here, BeamColor: "#7d2d6b"}
			},
			wantCalls:   []string{"account", "start"},
			wantAnchors: []string{""},
		},
		{
			name: "BeamRecordedHereWithNoColourRunsTheOwnerStepForOne",
			slug: "group",
			setup: func(w *createWorld) {
				w.owners.Entries["group"] = boardengine.OwnerEntry{IsProject: true, Beam: true, Owner: here}
			},
			wantCalls:   []string{"owner", "account", "start"},
			wantAnchors: []string{""},
		},
		{
			name: "PawlRunInFlightIsReportedLiveAndStartsNothing",
			slug: "group",
			setup: func(w *createWorld) {
				w.owners.Entries["group"] = boardengine.OwnerEntry{IsProject: true, Beam: true, Owner: here, BeamColor: "#7d2d6b"}
				w.runs["group"] = shedengine.StateRunning
				w.pairs["group"] = true
			},
			check: func(t *testing.T, got createResult) {
				if want := "run `lym batten status group` to follow the run"; !got.RunLive || got.RunStarted || got.WayForward != want {
					t.Errorf("create envelope = %+v; want the run live, none started and the way forward %q alone", got, want)
				}
			},
		},
		{
			name: "SelfDrivenBeamThatIsUpWithItsOrchDownNamesBeamStart",
			slug: "group",
			setup: func(w *createWorld) {
				w.owners.Entries["group"] = boardengine.OwnerEntry{IsProject: true, Beam: true, Owner: here, BeamColor: "#7d2d6b"}
				w.runs["group"] = shedengine.StateRunning
				w.pairs["group"] = true
				w.orchDown["group"] = true
			},
			check: func(t *testing.T, got createResult) {
				if want := "run `lym batten status group` to follow the run; its orch is down: run `lym beam start group` to start it"; got.WayForward != want {
					t.Errorf("create way forward = %q; want %q", got.WayForward, want)
				}
			},
		},
		{
			name: "SelfDrivenBeamWhoseOrchDoesNotReadNamesTheCauseAndBeamStart",
			slug: "group",
			setup: func(w *createWorld) {
				w.owners.Entries["group"] = boardengine.OwnerEntry{IsProject: true, Beam: true, Owner: here, BeamColor: "#7d2d6b"}
				w.runs["group"] = shedengine.StateRunning
				w.pairs["group"] = true
				w.orchErr = errors.New("reed state unreadable")
			},
			check: func(t *testing.T, got createResult) {
				if !strings.Contains(got.WayForward, "reed state unreadable") || !strings.Contains(got.WayForward, "`lym beam start group`") {
					t.Errorf("create way forward = %q; want the unread cause and `lym beam start group`", got.WayForward)
				}
			},
		},
		{
			name:   "FlaggedBeamWithNoRunStatusStartsItsRunAgainWithTheAnchorTyped",
			slug:   "group",
			anchor: "y",
			setup: func(w *createWorld) {
				w.owners.Entries["group"] = boardengine.OwnerEntry{IsProject: true, Beam: true, Owner: here, BeamColor: "#7d2d6b"}
			},
			wantCalls:   []string{"account", "start"},
			wantAnchors: []string{"y"},
			check: func(t *testing.T, got createResult) {
				if got.OwnerRecorded || got.RootDriven || !got.RunStarted || !strings.Contains(got.WayForward, "lym batten status group") {
					t.Errorf("create envelope = %+v; want no owner write, the beam left self-driven, the run started and `lym batten status group` named", got)
				}
			},
		},
		{
			name: "DoneMotifRunWithItsPairGoneIsClearedBeforeThePawlRunStarts",
			slug: "group",
			setup: func(w *createWorld) {
				w.runs["group"] = shedengine.StateDone
				w.motifRuns["group"] = true
			},
			wantCalls:   []string{"owner", "clear", "account", "start"},
			wantAnchors: []string{""},
			check: func(t *testing.T, got createResult) {
				if !got.MotifRunCleared || !got.RunStarted {
					t.Errorf("create envelope = %+v; want the motif run cleared and the pawl run started", got)
				}
			},
		},
		{
			name: "DoneRunOfAnotherRecipeIsLeftForTheStartToRefuse",
			slug: "group",
			setup: func(w *createWorld) {
				w.runs["group"] = shedengine.StateDone
			},
			wantCalls:   []string{"owner", "clear", "account", "start"},
			wantAnchors: []string{""},
			check: func(t *testing.T, got createResult) {
				if got.MotifRunCleared {
					t.Errorf("create envelope = %+v; want no run cleared", got)
				}
			},
		},
		{
			name: "DoneRunWhosePairIsStillHereIsNotOfferedForClearing",
			slug: "group",
			setup: func(w *createWorld) {
				w.runs["group"] = shedengine.StateDone
				w.motifRuns["group"] = true
				w.pairs["group"] = true
			},
			wantCalls:   []string{"owner", "account", "start"},
			wantAnchors: []string{""},
			check: func(t *testing.T, got createResult) {
				if got.MotifRunCleared {
					t.Errorf("create envelope = %+v; want no run cleared while the pair stands", got)
				}
			},
		},
		{
			name: "RefusedFirstPassIsTheVerbsErrorCarryingTheEnvelopesError",
			slug: "group",
			setup: func(w *createWorld) {
				w.envelope = map[string]any{"ok": false, "error": "a hub pause covers the prime"}
			},
			wantErr:     []string{"a hub pause covers the prime", "lym beam create group"},
			wantCalls:   []string{"owner", "account", "start"},
			wantAnchors: []string{""},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w := newCreateWorld()
			if tt.setup != nil {
				tt.setup(w)
			}

			got, err := create(w.deps(), tt.slug, tt.anchor)

			if len(tt.wantErr) > 0 {
				if err == nil {
					t.Fatalf("create(%q) = nil; want a refusal naming %v", tt.slug, tt.wantErr)
				}
				for _, want := range tt.wantErr {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("create(%q) error = %q; want it to name %q", tt.slug, err.Error(), want)
					}
				}
				if strings.Contains(err.Error(), "lym beam promote") {
					t.Errorf("create(%q) error = %q; want no lym beam promote", tt.slug, err.Error())
				}
				if got.RunStarted {
					t.Errorf("create(%q) envelope = %+v; want no run started by a refused create", tt.slug, got)
				}
			} else if err != nil {
				t.Fatalf("create(%q) = %v; want it to finish", tt.slug, err)
			}
			if !slices.Equal(w.calls, tt.wantCalls) {
				t.Errorf("create(%q) ran %v; want %v", tt.slug, w.calls, tt.wantCalls)
			}
			if !slices.Equal(w.startAnchors, tt.wantAnchors) {
				t.Errorf("create(%q) started the run with the anchors %q; want %q", tt.slug, w.startAnchors, tt.wantAnchors)
			}
			if len(tt.wantErr) == 0 && got.Worktree != "/hub/"+tt.slug {
				t.Errorf("create(%q) envelope = %+v; want the beam's worktree", tt.slug, got)
			}
			if tt.check != nil {
				tt.check(t, got)
			}
			if tt.wantEntry != nil {
				entry := w.owners.Entries[tt.slug]
				colored := entry.BeamColor != ""
				entry.BeamColor = ""
				if !colored || entry != *tt.wantEntry {
					t.Errorf("create(%q) left the entry %+v; want %+v with a colour", tt.slug, w.owners.Entries[tt.slug], *tt.wantEntry)
				}
			}
		})
	}
}

func TestCreate_StepFailureNamesTheRerun(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name      string
		fail      func(deps *createDeps)
		want      string
		wantOwner bool
	}{
		{
			name: "OwnerWriteFailure",
			fail: func(deps *createDeps) {
				deps.SetOwners = func(boardengine.OwnerRequest) (boardengine.OwnerWrite, error) {
					return boardengine.OwnerWrite{}, errors.New("push refused")
				}
			},
			want: "push refused",
		},
		{
			name: "RunStartFailure",
			fail: func(deps *createDeps) {
				deps.StartRun = func(string, string) (map[string]any, error) { return nil, errors.New("arm failed") }
			},
			want:      "arm failed",
			wantOwner: true,
		},
		{
			name: "AccountResolveFailure",
			fail: func(deps *createDeps) {
				deps.ResolveAccount = func(string) error { return errors.New("no account the hub's letters map to holds a login") }
			},
			want:      "no account the hub's letters map to holds a login",
			wantOwner: true,
		},
		{
			name: "MotifRunClearFailure",
			fail: func(deps *createDeps) {
				deps.RunStatus = func(string) (shedengine.State, bool, error) { return shedengine.StateDone, true, nil }
				deps.ClearMotifRun = func(string) (bool, error) { return false, errors.New("records commit refused") }
			},
			want:      "records commit refused",
			wantOwner: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w := newCreateWorld()
			deps := w.deps()
			tt.fail(&deps)

			got, err := create(deps, "group", "")

			if err == nil || !strings.Contains(err.Error(), tt.want) || !strings.Contains(err.Error(), "lym beam create group") {
				t.Fatalf("create = %v; want the failure %q and a re-run of `lym beam create group`", err, tt.want)
			}
			if got.OwnerRecorded != tt.wantOwner || got.RunStarted {
				t.Errorf("result = %+v; want the owner recorded = %v and no run started", got, tt.wantOwner)
			}
		})
	}
}
