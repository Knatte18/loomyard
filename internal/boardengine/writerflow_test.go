// writerflow_test.go drives the writes of the owners, the adopt hold and the machine registry, each on a hub of its own.
// Each write runs on the hub's board while a second clone of origin stands for another machine.
// It covers what only git shows: the commit and push, a pull or push origin turns away, and a push a held lock defers.

package boardengine_test

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// deadOrigin is an origin URL nothing answers.
const deadOrigin = "http://127.0.0.1:1/board.git"

// writerHub is the prime-anchored hub whose seeded board is on origin, with neve as the prime owner.
// The seed holds alpha and beta, root tasks;
// boxed, a beam project owned by box, with away and held, run-held, as its members.
// It also holds grouping, a project, beamer, an unowned beam project, and a tracked file notes/x.md.
var writerHub = hubforge.Registration{
	Key:  "boardengine-writer",
	Base: hubforge.Shape{Anchor: "."},
	Build: func(tb testing.TB, h *hubforge.Hub) {
		// entry returns the seed JSON of one entry.
		// extra is further JSON members, each led by a comma.
		entry := func(id int, slug, kind, extra string) string {
			content, err := json.Marshal(map[string]any{"id": id, "slug": slug, "title": slug, "kind": kind, "labels": []string{"bug"}})
			if err != nil {
				tb.Fatalf("marshal the seed entry %s: %v", slug, err)
			}
			return strings.TrimSuffix(string(content), "}") + extra + "}"
		}
		held, err := json.Marshal(boardengine.RunStatus("running", "Weave"))
		if err != nil {
			tb.Fatalf("marshal the held status: %v", err)
		}
		entries := []string{
			entry(0, "alpha", "task", ""),
			entry(1, "beta", "task", ""),
			entry(2, "away", "task", `,"project":"boxed"`),
			entry(3, "held", "task", `,"project":"boxed","status":`+string(held)),
			entry(4, "grouping", "project", ""),
			entry(5, "beamer", "project", `,"beam":true`),
			entry(6, "boxed", "project", `,"beam":true,"owner_machine":"box","beam_color":"#7d2d6b"`),
		}
		board := h.BoardDir()
		seed := `{"version":1,"prime_owner":"neve","entries":[` + strings.Join(entries, ",") + `]}`
		gitkit.CommitFile(tb, board, boardengine.BoardFileRel(), seed, "seed board")
		gitkit.CommitFile(tb, board, "notes/x.md", "one\n", "seed notes")
		gitkit.Git(tb, board, "push", "origin", "HEAD")
	},
}

// otherMachineEdits changes the board file of the clone at dir through mutate, then commits and pushes it to origin.
// entry returns the named entry of the board.
func otherMachineEdits(t *testing.T, dir string, mutate func(board map[string]any, entry func(slug string) map[string]any)) {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(dir, boardengine.BoardFileRel()))
	if err != nil {
		t.Fatalf("read the second clone's board: %v", err)
	}
	var board map[string]any
	if err := json.Unmarshal(content, &board); err != nil {
		t.Fatalf("decode the second clone's board: %v", err)
	}
	mutate(board, func(slug string) map[string]any {
		for _, raw := range board["entries"].([]any) {
			if entry := raw.(map[string]any); entry["slug"] == slug {
				return entry
			}
		}
		t.Fatalf("the second clone's board holds no entry %s", slug)
		return nil
	})
	changed, err := json.Marshal(board)
	if err != nil {
		t.Fatalf("encode the second clone's board: %v", err)
	}
	gitkit.CommitFile(t, dir, boardengine.BoardFileRel(), string(changed), "other machine writes")
	gitkit.Git(t, dir, "push", "origin", "HEAD")
}

// pullClone pulls origin's commits into the clone at dir.
func pullClone(t *testing.T, dir string) {
	t.Helper()
	gitkit.Git(t, dir, "pull", "-q")
}

// requireHoldRefusal returns err as the *boardengine.HoldRefusal it must be.
func requireHoldRefusal(t *testing.T, err error) *boardengine.HoldRefusal {
	t.Helper()
	var refusal *boardengine.HoldRefusal
	if !errors.As(err, &refusal) {
		t.Fatalf("error = %v; want a *HoldRefusal", err)
	}
	return refusal
}

// Not parallel: the last row sets the environment, which a parallel ancestor forbids.
func TestConcurrentWriterFlow(t *testing.T) {
	tiergate.Require(t, 1)

	at := time.Date(2026, 11, 17, 9, 0, 0, 0, time.UTC)
	here := machinename.Identity{ID: "id-a", Name: "neve"}
	there := machinename.Identity{ID: "id-b", Name: "osl46"}
	// parentOf returns the project slug is a member of, or an empty string for any other slug.
	parentOf := func(slug string) (string, error) {
		if slug == "away" || slug == "held" {
			return "boxed", nil
		}
		return "", nil
	}
	// adopt returns the request for identity's machine to adopt slugs at the time at.
	adopt := func(identity machinename.Identity, slugs ...string) boardengine.AdoptRequest {
		return boardengine.AdoptRequest{Machine: identity.Name, Identity: identity, Slugs: slugs, Now: at, ParentOf: parentOf}
	}
	// noWait returns a Sleep that fails the row, for a write that must not wait.
	noWait := func(t *testing.T) func(time.Duration) {
		return func(d time.Duration) { t.Errorf("SetOwners slept %v; want no wait", d) }
	}

	// setUpAtOrigin returns one row's board, its second clone of the same origin, origin's repository and the reads of it.
	setUpAtOrigin := func(t *testing.T) (board, other, origin string, originHead func() string, originOwners func() boardengine.Owners) {
		t.Helper()
		h := hubforge.CopyRegistered(t, &writerHub)
		boardkit.InstallReplay(t)
		board = h.BoardDir()
		branch := gitkit.CurrentBranch(t, board)
		other = filepath.Join(t.TempDir(), "other")
		gitkit.MustRun(t, filepath.Dir(other), "git", "clone", "-q", "-b", branch, filepath.ToSlash(h.RecordsBare), other)
		originHead = func() string { return tipOf(t, h.RecordsBare, branch) }
		originOwners = func() boardengine.Owners {
			t.Helper()
			owners, err := boardengine.ParseOwners([]byte(gitkit.Git(t, h.RecordsBare, "show", branch+":"+boardengine.BoardFileRel())))
			if err != nil {
				t.Fatalf("parse origin's board: %v", err)
			}
			return owners
		}
		return board, other, h.RecordsBare, originHead, originOwners
	}
	// setUp is setUpAtOrigin for a row that reaches origin through its reads alone.
	setUp := func(t *testing.T) (board, other string, originHead func() string, originOwners func() boardengine.Owners) {
		t.Helper()
		board, other, _, originHead, originOwners = setUpAtOrigin(t)
		return board, other, originHead, originOwners
	}
	// wantOriginHolder fails the row unless the one hold in owners is machine's.
	wantOriginHolder := func(t *testing.T, owners boardengine.Owners, machine string) {
		t.Helper()
		if len(owners.Holds) != 1 || owners.Holds[0].Machine != machine {
			t.Errorf("origin holds = %+v; want the one hold of %s", owners.Holds, machine)
		}
	}
	// mustAdopt writes the adopt req asks for to board and returns the write, which must succeed.
	mustAdopt := func(t *testing.T, board string, req boardengine.AdoptRequest) boardengine.AdoptWrite {
		t.Helper()
		got, err := boardengine.WriteAdopt(board, req)
		if err != nil {
			t.Fatalf("WriteAdopt() error = %v; want nil", err)
		}
		return got
	}
	// changeBeta changes the brief of the entry beta.
	changeBeta := func(board map[string]any, entry func(string) map[string]any) {
		entry("beta")["brief"] = "changed elsewhere"
	}

	rows := []struct {
		name string
		run  func(t *testing.T)
	}{
		{"EachWriterLandsOnOriginBeforeItReturnsAndAnotherMachinesHoldStands", func(t *testing.T) {
			board, _, originHead, originOwners := setUp(t)
			seed := originHead()

			got := mustAdopt(t, board, adopt(here, "boxed", "beamer"))
			wantSubjects := []boardengine.HoldSubject{{Subject: "boxed", PriorOwner: "box"}, {Subject: "beamer", PriorOwner: "neve"}}
			if got.Kept || got.Hold.Machine != "neve" || got.Hold.Kind != boardengine.HoldKindAdopt || !slices.Equal(got.Hold.Subjects, wantSubjects) {
				t.Errorf("WriteAdopt() Hold = %+v, Kept %v; want a new adopt hold of neve over %v", got.Hold, got.Kept, wantSubjects)
			}
			origin := originOwners()
			if origin.Entries["boxed"].Owner != "neve" || origin.Entries["beamer"].Owner != "neve" {
				t.Errorf("origin owners = boxed %q, beamer %q; want neve for both", origin.Entries["boxed"].Owner, origin.Entries["beamer"].Owner)
			}
			if len(origin.Holds) != 1 || !slices.Equal(origin.Holds[0].Subjects, wantSubjects) {
				t.Errorf("origin holds = %+v; want the one hold over %v", origin.Holds, wantSubjects)
			}
			if want := (boardengine.Registry{"id-a": {Name: "neve"}}); !reflect.DeepEqual(origin.Registry, want) {
				t.Errorf("origin registry = %v; want %v", origin.Registry, want)
			}
			if count := gitkit.Git(t, board, "rev-list", "--count", seed+".."+originHead()); count != "1" {
				t.Errorf("commits on origin since the seed = %s; want 1, the hold, the owners and the registry in one commit", count)
			}

			fixed, err := boardengine.FixHold(board, here, "fix-7", map[string]int{"beamer": 2})
			if err != nil {
				t.Fatalf("FixHold() error = %v; want nil", err)
			}
			wantFixed := []boardengine.HoldSubject{{Subject: "boxed", PriorOwner: "box"}, {Subject: "beamer", PriorOwner: "neve", Tries: 2}}
			for name, hold := range map[string]boardengine.Hold{"returned": fixed, "origin": originOwners().Holds[0]} {
				if hold.Kind != boardengine.HoldKindAdoptFix || hold.FixTask != "fix-7" || hold.FixMachine != "neve" || hold.Machine != "neve" || !slices.Equal(hold.Subjects, wantFixed) {
					t.Errorf("%s hold = %+v; want neve's adopt-fix hold of fix-7 over %v", name, hold, wantFixed)
				}
			}

			if cleared, err := boardengine.ClearHold(board, here); err != nil || !cleared {
				t.Fatalf("ClearHold() = %v, %v; want true, nil", cleared, err)
			}
			if holds := originOwners().Holds; len(holds) != 0 {
				t.Errorf("origin holds = %+v; want none", holds)
			}
			if cleared, err := boardengine.ClearHold(board, here); err != nil || cleared {
				t.Errorf("ClearHold() again = %v, %v; want false, nil when no hold stands", cleared, err)
			}

			mustAdopt(t, board, adopt(there, "boxed"))
			wantOriginHolder(t, originOwners(), "osl46")

			head := originHead()
			// wantUnmoved fails the row when origin's head differs from head, and names after as what moved it.
			wantUnmoved := func(after string) {
				t.Helper()
				if got := originHead(); got != head {
					t.Errorf("origin head = %s after %s; want it to stay %s", got, after, head)
				}
			}
			if again := mustAdopt(t, board, adopt(there, "boxed")); !again.Kept {
				t.Errorf("WriteAdopt() again = %+v; want osl46's hold kept", again)
			}
			wantUnmoved("a repeat")
			_, err = boardengine.WriteAdopt(board, adopt(here, "beamer"))
			if refusal := requireHoldRefusal(t, err); refusal.Machine != "osl46" {
				t.Errorf("WriteAdopt() over osl46's hold error = %v; want it to name osl46", refusal)
			}
			wantUnmoved("a refused adopt")
		}},
		{"ARejectedPushMeetingNoNewHoldReplaysAndLands", func(t *testing.T) {
			board, other, _, originOwners := setUp(t)
			req := adopt(here, "beamer")
			req.BeforePush = func() { otherMachineEdits(t, other, changeBeta) }

			got := mustAdopt(t, board, req)
			if got.Hold.Machine != "neve" || !slices.Equal(got.Recorded, []string{"beamer"}) {
				t.Errorf("WriteAdopt() = %+v; want neve's hold and beamer recorded", got)
			}
			origin := originOwners()
			if origin.Entries["beamer"].Owner != "neve" || len(origin.Holds) != 1 {
				t.Errorf("origin beamer owner %q, holds %+v; want neve and the one hold", origin.Entries["beamer"].Owner, origin.Holds)
			}
			pullClone(t, other)
			if content, err := os.ReadFile(filepath.Join(other, boardengine.BoardFileRel())); err != nil || !strings.Contains(string(content), "changed elsewhere") {
				t.Errorf("origin's board lost the other clone's change (read error %v)", err)
			}
		}},
		{"TwoClonesAdoptingTheSameBeamEndWithOneOwnerAndTheLoserRefusesNamingTheWinner", func(t *testing.T) {
			board, other, _, originOwners := setUp(t)
			req := adopt(here, "beamer")
			req.BeforePush = func() { mustAdopt(t, other, adopt(there, "beamer")) }

			_, err := boardengine.WriteAdopt(board, req)

			if refusal := requireHoldRefusal(t, err); refusal.Machine != "osl46" {
				t.Errorf("WriteAdopt() error = %v; want it to name the winner osl46", refusal)
			}
			origin := originOwners()
			wantOriginHolder(t, origin, "osl46")
			if owner := origin.Entries["beamer"].Owner; owner != "osl46" {
				t.Errorf("origin owner of beamer = %q; want the winner osl46", owner)
			}
		}},
		{"AFixHoldRejectedOverATakeHoldRefusesNamingTheOtherMachine", func(t *testing.T) {
			board, other, _, originOwners := setUp(t)
			mustAdopt(t, board, adopt(here, "beamer"))
			boardengine.SetHoldSetterBeforePush(board, func() {
				take := adopt(there, "beamer")
				take.TakeHold = true
				mustAdopt(t, other, take)
			})

			_, err := boardengine.FixHold(board, here, "fix-7", map[string]int{"beamer": 1})

			if refusal := requireHoldRefusal(t, err); refusal.Machine != "osl46" {
				t.Errorf("FixHold() error = %v; want it to name osl46", refusal)
			}
			wantOriginHolder(t, originOwners(), "osl46")
		}},
		{"AHoldOverABeamThatLandedIsAdoptedAgainOverTheRestAndCleared", func(t *testing.T) {
			board, other, _, originOwners := setUp(t)
			mustAdopt(t, board, adopt(here, "beamer", "boxed"))
			pullClone(t, other)
			otherMachineEdits(t, other, func(_ map[string]any, entry func(string) map[string]any) {
				entry("beamer")["status"] = boardengine.StatusDone
			})

			again := mustAdopt(t, board, adopt(here, "boxed"))

			want := []boardengine.HoldSubject{{Subject: "boxed", PriorOwner: "box"}}
			if !again.Kept || !slices.Equal(again.Hold.Subjects, want) {
				t.Errorf("WriteAdopt() after beamer landed = %+v; want the standing hold kept over %v", again, want)
			}
			if cleared, err := boardengine.ClearHold(board, here); err != nil || !cleared {
				t.Errorf("ClearHold() = %v, %v; want true, nil", cleared, err)
			}
			if holds := originOwners().Holds; len(holds) != 0 {
				t.Errorf("origin holds = %+v; want none", holds)
			}
		}},
		{"AClearHoldWhoseReplayLostItsRemovalRefuses", func(t *testing.T) {
			board, other, _, originOwners := setUp(t)
			mustAdopt(t, board, adopt(here, "beamer"))
			boardengine.SetHoldSetterBeforePush(board, func() {
				if _, err := boardengine.FixHold(other, here, "fix-9", map[string]int{"beamer": 5}); err != nil {
					t.Errorf("second clone FixHold() error = %v; want nil", err)
				}
			})

			cleared, err := boardengine.ClearHold(board, here)

			if refusal := requireHoldRefusal(t, err); refusal.Machine != "" || !refusal.OwnStands || cleared {
				t.Errorf("ClearHold() = %v, %v; want false and a refusal naming no machine with this machine's hold standing", cleared, refusal)
			}
			wantOriginHolder(t, originOwners(), "neve")
		}},
		{"TheFirstOwnerWriteIsCommittedWithTheRenderAndPushed", func(t *testing.T) {
			board, _, originHead, originOwners := setUp(t)

			got, err := boardengine.SetOwners(board, boardengine.OwnerRequest{Machine: "neve", Slugs: []string{"beamer"}, Sleep: noWait(t)})

			if err != nil {
				t.Fatalf("SetOwners() error = %v; want nil", err)
			}
			if !slices.Equal(got.Recorded, []string{"beamer"}) || got.Lost != nil {
				t.Errorf("SetOwners() = %+v; want beamer recorded and nothing lost", got)
			}
			origin := originOwners()
			if origin.Entries["beamer"].Owner != "neve" || origin.Prime != "neve" {
				t.Errorf("origin owner of beamer = %q, prime %q; want neve for both", origin.Entries["beamer"].Owner, origin.Prime)
			}
			readme, err := os.ReadFile(filepath.Join(board, "README.md"))
			if want := "Prime owner: `neve`.\n"; err != nil || !strings.Contains(string(readme), want) {
				t.Errorf("README.md = %q, error %v; want it to contain %q", readme, err, want)
			}
			committed := strings.Fields(gitkit.Git(t, board, "show", "--name-only", "--format=", originHead()))
			for _, name := range []string{boardengine.BoardFileRel(), "README.md", boardengine.BoardDataFile, boardengine.BoardPageFile} {
				if !slices.Contains(committed, name) {
					t.Errorf("origin's newest commit holds %v; want it to hold %s", committed, name)
				}
			}
			if subject, want := gitkit.Git(t, board, "log", "-1", "--format=%s", originHead()), "board: owner neve for beamer"; subject != want {
				t.Errorf("origin head subject = %q; want %q", subject, want)
			}
		}},
		{"AnOwnerWriteLosesToOriginsCompetingWrite", func(t *testing.T) {
			board, other, _, originOwners := setUp(t)

			got, err := boardengine.SetOwners(board, boardengine.OwnerRequest{
				Machine: "neve", Slugs: []string{"beamer"}, Sleep: noWait(t),
				BeforePush: func() {
					otherMachineEdits(t, other, func(_ map[string]any, entry func(string) map[string]any) {
						entry("beamer")["owner_machine"] = "box"
					})
				},
			})

			if err != nil {
				t.Fatalf("SetOwners() error = %v; want nil", err)
			}
			if len(got.Recorded) != 0 || !maps.Equal(got.Lost, map[string]string{"beamer": "box"}) {
				t.Errorf("SetOwners() = Recorded %v, Lost %v; want none recorded and beamer lost to box", got.Recorded, got.Lost)
			}
			if owner := originOwners().Entries["beamer"].Owner; owner != "box" {
				t.Errorf("origin owner of beamer = %q; want origin's own value box to stand", owner)
			}
		}},
		{"AReplaceWriteSelectsItsEntriesAfterThePull", func(t *testing.T) {
			board, other, originHead, originOwners := setUp(t)
			otherMachineEdits(t, other, func(doc map[string]any, _ func(string) map[string]any) {
				doc["prime_owner"] = "box"
				doc["entries"] = append(doc["entries"].([]any), map[string]any{
					"id": 7, "slug": "oldbeam", "title": "oldbeam", "kind": "project", "labels": []string{"bug"}, "beam": true, "owner_machine": "box",
				})
			})

			got, err := boardengine.SetOwners(board, boardengine.OwnerRequest{Machine: "neve", Replace: []string{"box", "", "old"}, Sleep: noWait(t)})

			if err != nil {
				t.Fatalf("SetOwners() error = %v; want nil", err)
			}
			if recorded, want := slices.Sorted(slices.Values(got.Recorded)), []string{"boxed", "oldbeam", boardengine.OwnerWritePrime}; !slices.Equal(recorded, want) {
				t.Errorf("SetOwners() Recorded = %v; want %v", recorded, want)
			}
			origin := originOwners()
			if origin.Entries["oldbeam"].Owner != "neve" || origin.Prime != "neve" {
				t.Errorf("origin owner of oldbeam = %q, prime %q; want neve for both", origin.Entries["oldbeam"].Owner, origin.Prime)
			}
			if subject, want := gitkit.Git(t, board, "log", "-1", "--format=%s", originHead()), "board: owner neve replacing box, old"; subject != want {
				t.Errorf("origin head subject = %q; want %q", subject, want)
			}
		}},
		{"AForgottenNameLeavesThisMachinesHoldItsOwn", func(t *testing.T) {
			board, _, _, originOwners := setUp(t)
			mustAdopt(t, board, adopt(here, "beamer"))
			renamed := machinename.Identity{ID: here.ID, Name: "osl46", Former: []string{here.Name}}
			if _, err := boardengine.RegisterMachine(board, boardengine.Registration{Identity: renamed}); err != nil {
				t.Fatalf("RegisterMachine() of the new name = %v; want nil", err)
			}
			forgetting := machinename.Identity{ID: here.ID, Name: "osl46", Forgotten: []string{here.Name}}

			if _, err := boardengine.RegisterMachine(board, boardengine.Registration{Identity: forgetting, Forget: []string{here.Name}}); err != nil {
				t.Fatalf("RegisterMachine() of the forget = %v; want nil", err)
			}

			origin := originOwners()
			wantOriginHolder(t, origin, "osl46")
			if want := []boardengine.HoldSubject{{Subject: "beamer", PriorOwner: "osl46"}}; len(origin.Holds) == 1 && !slices.Equal(origin.Holds[0].Subjects, want) {
				t.Errorf("origin hold subjects = %+v; want %+v", origin.Holds[0].Subjects, want)
			}
			if cleared, err := boardengine.ClearHold(board, forgetting); err != nil || !cleared {
				t.Errorf("ClearHold() after the forget = %t, %v; want true, nil", cleared, err)
			}
		}},
		{"ARepeatRegistrationWaitsForNoPushAndAClashingNameIsRefused", func(t *testing.T) {
			board, other, originHead, originOwners := setUp(t)
			reg := boardengine.Registration{Identity: machinename.Identity{ID: "id-a", Name: "osl46", Former: []string{"neve"}}}

			if wrote, err := boardengine.RegisterMachine(board, reg); err != nil || !wrote {
				t.Fatalf("RegisterMachine() = %t, %v; want true, nil", wrote, err)
			}
			want := boardengine.Registry{"id-a": {Name: "osl46", Former: []string{"neve"}}}
			if got := originOwners().Registry; !reflect.DeepEqual(got, want) {
				t.Errorf("origin registry = %v; want %v", got, want)
			}
			head := originHead()
			// Another write's commit is still unpushed, and a repeat must not push it before it returns.
			gitkit.CommitFile(t, board, "notes/y.md", "two\n", "another write")
			if wrote, err := boardengine.RegisterMachine(board, reg); err != nil || wrote {
				t.Fatalf("RegisterMachine() again = %t, %v; want false, nil", wrote, err)
			}
			if got := originHead(); got != head {
				t.Errorf("origin head = %s after a repeat; want it to stay %s", got, head)
			}

			wrote, err := boardengine.RegisterMachine(other, boardengine.Registration{Identity: machinename.Identity{ID: "id-b", Name: "osl46"}})

			var refusal *boardengine.RegistrationError
			if !errors.As(err, &refusal) || wrote {
				t.Fatalf("RegisterMachine() from the second clone = %t, %v; want false and a *RegistrationError", wrote, err)
			}
			if refusal.Machine != "osl46" {
				t.Errorf("refusal machine = %q; want osl46", refusal.Machine)
			}
			if got := originHead(); got != head {
				t.Errorf("origin head = %s after a refusal; want it to stay %s", got, head)
			}
		}},
	}

	refusals := []struct {
		name string
		// setup runs before SetOwners, and may return a BeforePush.
		setup      func(t *testing.T, board, other string) (beforePush func())
		wantIs     error
		wantSubstr string
		// wantKept requires the owner commit to stay in the local board, ahead of origin.
		wantKept bool
		// wantBackoff is the delays the push to origin waits out between its attempts.
		wantBackoff []time.Duration
	}{
		{
			name: "AnUnreachableOriginAtThePull",
			setup: func(t *testing.T, board, _ string) func() {
				gitkit.AllowHTTPTransport(t, board)
				gitkit.Git(t, board, "remote", "set-url", "origin", deadOrigin)
				return nil
			},
			wantIs: boardengine.ErrOwnerOriginUnreachable,
		},
		{
			name: "ATransportFailureAtThePush",
			setup: func(t *testing.T, board, _ string) func() {
				gitkit.AllowHTTPTransport(t, board)
				return func() { gitkit.Git(t, board, "remote", "set-url", "origin", deadOrigin) }
			},
			wantIs:      boardengine.ErrOwnerOriginUnreachable,
			wantKept:    true,
			wantBackoff: []time.Duration{time.Second, 2 * time.Second, 4 * time.Second},
		},
		{
			name: "ADirtyPull",
			setup: func(t *testing.T, board, other string) func() {
				dirtyBoardFile(t, board, "notes/x.md", "mine\n")
				gitkit.CommitFile(t, other, "notes/x.md", "theirs\n", "other edit")
				gitkit.Git(t, other, "push", "origin", "HEAD")
				return nil
			},
			wantSubstr: "lym board sync",
		},
	}
	for _, tt := range refusals {
		rows = append(rows, struct {
			name string
			run  func(t *testing.T)
		}{"AnOwnerWriteRefuses_" + tt.name, func(t *testing.T) {
			board, other, originHead, _ := setUp(t)
			seed := originHead()
			beforePush := tt.setup(t, board, other)
			headBefore := gitkit.RevParse(t, board, "HEAD")
			boardPath := filepath.Join(board, boardengine.BoardFileRel())
			boardBefore, err := os.ReadFile(boardPath)
			if err != nil {
				t.Fatalf("read the board file: %v", err)
			}

			var delays []time.Duration
			// recordDelay adds delay to delays.
			recordDelay := func(delay time.Duration) { delays = append(delays, delay) }
			got, err := boardengine.SetOwners(board, boardengine.OwnerRequest{Machine: "neve", Slugs: []string{"beamer"}, BeforePush: beforePush, Sleep: noWait(t), BackoffSleep: recordDelay})

			if !slices.Equal(delays, tt.wantBackoff) {
				t.Errorf("SetOwners() backoff delays = %v; want %v", delays, tt.wantBackoff)
			}
			if err == nil {
				t.Fatalf("SetOwners() error = nil; want a refusal")
			}
			if tt.wantIs != nil && !errors.Is(err, tt.wantIs) {
				t.Errorf("SetOwners() error = %v; want it to match %v", err, tt.wantIs)
			}
			if !strings.Contains(err.Error(), tt.wantSubstr) {
				t.Errorf("SetOwners() error = %v; want it to name %q", err, tt.wantSubstr)
			}
			if len(got.Recorded) != 0 {
				t.Errorf("SetOwners() Recorded = %v; want none", got.Recorded)
			}

			headAfter := gitkit.RevParse(t, board, "HEAD")
			if tt.wantKept {
				if headAfter == headBefore {
					t.Errorf("local head = %s; want the owner commit kept on top of it", headAfter)
				}
				if origin := originHead(); origin != seed {
					t.Errorf("origin head = %s; want the seed %s, since the push failed", origin, seed)
				}
				return
			}
			boardAfter, err := os.ReadFile(boardPath)
			if err != nil {
				t.Fatalf("read the board file: %v", err)
			}
			if headAfter != headBefore || string(boardAfter) != string(boardBefore) {
				t.Errorf("a refused write changed the local board: head %s -> %s", headBefore, headAfter)
			}
		}})
	}

	// The other clone moves origin by a change to another entry, so the first push is rejected,
	// and the held board lock defers the replay that would retry it.
	deferrals := []struct {
		name string
		// releaseOnWait is the wait, counted from one, that releases the held board lock, so the next push lands.
		// Zero keeps the lock held, and the push is still deferred after the retry.
		releaseOnWait int
		// claim makes the write a claim,
		// which stays committed for a later push when the push is still deferred after its retry.
		claim bool
		// pushedMeanwhile makes another process push the write's commit and commit a write of its own before the first push.
		pushedMeanwhile bool
		// newerDuringPush makes another write commit to the board while origin receives the replayed commit.
		newerDuringPush bool
		// wantWaits is the count of retry waits the write makes.
		wantWaits int
	}{
		{name: "RetriedPushLands", releaseOnWait: 1, wantWaits: 1},
		{name: "OwnerPushHeldPastItsRetryLandsThroughABoardSync", releaseOnWait: 2, wantWaits: 2},
		{name: "OwnerSyncWhoseLockStaysHeldIsRetried", releaseOnWait: 3, wantWaits: 3},
		{name: "ClaimPushStillAheadIsKeptForTheBoardPusher", claim: true, wantWaits: 1},
		{name: "ACommitAnotherProcessPushedCountsAsPushedBehindANewerWrite", releaseOnWait: 1, pushedMeanwhile: true},
		{name: "AReplayedCommitCountsAsPushedBehindANewerWrite", releaseOnWait: 1, newerDuringPush: true, wantWaits: 1},
	}
	for _, tt := range deferrals {
		rows = append(rows, struct {
			name string
			run  func(t *testing.T)
		}{"ADeferredPush_" + tt.name, func(t *testing.T) {
			board, other, origin, _, originOwners := setUpAtOrigin(t)
			// commitOnReceive gives origin a hook that commits to the board while it receives a push.
			commitOnReceive := func() {
				hook := filepath.Join(origin, "hooks", "pre-receive")
				script := "#!/bin/sh\nunset $(git rev-parse --local-env-vars) GIT_QUARANTINE_PATH\n" +
					"git -C '" + filepath.ToSlash(board) + "' commit -q --allow-empty -m 'another write'\n"
				if err := os.WriteFile(hook, []byte(script), 0o755); err != nil {
					t.Fatalf("write the pre-receive hook: %v", err)
				}
			}

			var held *lock.FileLock
			// release releases the board lock in held, if there is one.
			release := func() {
				if held != nil {
					_ = held.Release()
					held = nil
				}
			}
			t.Cleanup(release)
			var waits []time.Duration
			req := boardengine.OwnerRequest{
				Machine: "neve", Slugs: []string{"beamer"},
				BeforePush: func() {
					if tt.pushedMeanwhile {
						if err := boardengine.Sync(context.Background(), board, false, false); err != nil {
							t.Fatalf("Sync() error = %v; want nil", err)
						}
						gitkit.CommitFile(t, board, "notes/y.md", "two\n", "another write")
						pullClone(t, other)
					}
					otherMachineEdits(t, other, changeBeta)
					if tt.newerDuringPush {
						commitOnReceive()
					}
					boardLockPath, err := fabricengine.BoltLockPath(board, fabriclayout.BoardWriteLockFile)
					if err != nil {
						t.Fatalf("locate the board write lock: %v", err)
					}
					lockHeld, acquired, err := lock.TryAcquireWriteLock(boardLockPath)
					if err != nil || !acquired {
						t.Fatalf("take the board write lock: acquired %v, error %v", acquired, err)
					}
					held = lockHeld
				},
				Sleep: func(d time.Duration) {
					waits = append(waits, d)
					if len(waits) == tt.releaseOnWait {
						release()
					}
				},
			}
			claim := boardengine.RunStatus("running", "Worktree-Create")
			if tt.claim {
				req.Claim = claim
			}

			got, err := boardengine.SetOwners(board, req)

			if err != nil {
				t.Fatalf("SetOwners() error = %v; want nil", err)
			}
			if len(waits) != tt.wantWaits || slices.ContainsFunc(waits, func(d time.Duration) bool { return d != time.Second }) {
				t.Errorf("SetOwners() waited %v; want %d waits of %v", waits, tt.wantWaits, time.Second)
			}
			if !slices.Equal(got.Recorded, []string{"beamer"}) {
				t.Errorf("SetOwners() Recorded = %v; want [beamer]", got.Recorded)
			}
			if !tt.claim {
				if owner := originOwners().Entries["beamer"].Owner; owner != "neve" {
					t.Errorf("origin owner of beamer = %q; want neve", owner)
				}
				return
			}
			// The claim stands committed in the local board, and origin holds none until a later push carries it.
			pullClone(t, other)
			for _, side := range []struct{ name, board, want string }{
				{"local", gitkit.Git(t, board, "show", "HEAD:"+boardengine.BoardFileRel()), claim},
				{"origin", gitkit.Git(t, other, "show", "HEAD:"+boardengine.BoardFileRel()), ""},
			} {
				tasks, err := boardengine.ParseBoardTasks([]byte(side.board))
				if err != nil {
					t.Fatalf("parse %s tasks: %v", side.name, err)
				}
				i := slices.IndexFunc(tasks, func(task boardengine.Task) bool { return task.Slug == "beamer" })
				if i < 0 {
					t.Fatalf("%s board.json holds no entry beamer", side.name)
				}
				status := ""
				if tasks[i].Status != nil {
					status = *tasks[i].Status
				}
				if status != side.want {
					t.Errorf("%s status of beamer = %q; want %q", side.name, status, side.want)
				}
			}
		}})
	}

	t.Run("Writes", func(t *testing.T) {
		for _, row := range rows {
			t.Run(row.name, func(t *testing.T) {
				t.Parallel()
				row.run(t)
			})
		}
	})

	t.Run("AnOwnerWriteUnderBoardSkipGitCommitsNothing", func(t *testing.T) {
		t.Setenv("BOARD_SKIP_GIT", "1")
		board, _, _, _ := setUp(t)
		head := gitkit.RevParse(t, board, "HEAD")

		got, err := boardengine.SetOwners(board, boardengine.OwnerRequest{Machine: "neve", Slugs: []string{"beamer"}, Sleep: noWait(t)})

		if err != nil {
			t.Fatalf("SetOwners() error = %v; want nil", err)
		}
		if !slices.Equal(got.Recorded, []string{"beamer"}) {
			t.Errorf("SetOwners() Recorded = %v; want [beamer]", got.Recorded)
		}
		owners, err := boardengine.ReadOwners(board)
		if err != nil {
			t.Fatalf("ReadOwners() error = %v", err)
		}
		if owners.Entries["beamer"].Owner != "neve" {
			t.Errorf("local owner of beamer = %q; want neve", owners.Entries["beamer"].Owner)
		}
		if after := gitkit.RevParse(t, board, "HEAD"); after != head {
			t.Errorf("local head = %s; want the seed %s, since BOARD_SKIP_GIT commits nothing", after, head)
		}
	})
}
