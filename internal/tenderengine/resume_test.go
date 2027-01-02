// resume_test.go drives the resume sequence, the revive sequence and the status read over fakes.

package tenderengine

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestResume(t *testing.T) {
	tiergate.Require(t, 0)
	pausedP1 := &shuttleengine.PausedError{Slug: "p1", Err: shuttleengine.ErrPaused}
	// addLiveP1 adds a live entry of scope p1 owning sessions, the pause that lands after the lift's lock.
	addLiveP1 := func(t *testing.T, e *env, sessions ...pauserecord.Session) {
		t.Helper()
		now := e.clock.Now()
		_, err := pauserecord.Update(e.path, now, func(r *pauserecord.Record) error {
			r.Live = append(r.Live, pauserecord.Entry{Scope: "p1", PausedAt: now, GraceEnd: now, Caller: "EXTERNAL", Sessions: sessions})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	// liveP1Sessions returns the sessions the live p1 entry owns, nil when none is live.
	liveP1Sessions := func(e *env) []pauserecord.Session {
		for _, entry := range e.record().Live {
			if entry.Scope == "p1" {
				return entry.Sessions
			}
		}
		return nil
	}
	tests := []struct {
		name string
		run  func(t *testing.T)
	}{
		{"each owned session gets one line, one a killed pause recorded included, and the entry moves to resumed", func(t *testing.T) {
			p1, p2 := newPair("p1", "a"), newPair("p2", "b")
			e := newEnv(t, p1, p2)
			e.seedLive(hubEntry(e.clock.Now(), recorded("p1", "a"), recorded("p2", "b")))

			report, err := e.resume("")

			if err != nil || !reflect.DeepEqual(report.Resumed, []string{pauserecord.ScopeHub}) || !reflect.DeepEqual(report.Lines, []string{"a", "b"}) {
				t.Fatalf("report %+v, err %v; want the hub entry resumed and a line for a and b", report, err)
			}
			if !reflect.DeepEqual(p1.sends, []string{"g-a"}) || !reflect.DeepEqual(p2.sends, []string{"g-b"}) {
				t.Errorf("sends %v and %v; want one line each", p1.sends, p2.sends)
			}
			record := e.record()
			if len(record.Live) != 0 || len(record.Resumed) != 1 || record.Resumed[0].ResumedAt.IsZero() {
				t.Errorf("record = %+v; want the entry moved to resumed with a time", record)
			}
		}},
		{"a dead strand, a held send and an open picker get no line, each named with its reason", func(t *testing.T) {
			p := newPair("p1", "dead", "held", "draft", "picker", "idle-at-pause")
			p.dead["g-dead"] = true
			p.sendErr["g-held"] = &shuttleengine.SessionBusyError{
				Reason: "a turn is running",
				Err:    fmt.Errorf("%w: strand: a turn is running; retry once the session is idle. The pane's last lines:\ntail", shuttleengine.ErrSessionBusy),
			}
			p.sendErr["g-draft"] = &shuttleengine.SessionBusyError{
				Reason: `the input box holds a draft: "x"`,
				Err:    fmt.Errorf("%w: strand: the input box holds a draft", shuttleengine.ErrSessionBusy),
			}
			p.sendErr["g-picker"] = fmt.Errorf("%w: strand g-picker: one interrupt key closed it", shuttleengine.ErrRewindPickerOpen)
			e := newEnv(t, p)
			e.seedLive(hubEntry(e.clock.Now(), recorded("p1", "dead"), recorded("p1", "held"), recorded("p1", "draft"), recorded("p1", "picker")))

			report, err := e.resume("")

			if err != nil {
				t.Fatal(err)
			}
			reasons := map[string]string{}
			for _, note := range report.NoLine {
				reasons[note.Strand] = note.Reason
			}
			if reason := reasons["picker"]; !strings.HasPrefix(reason, "the send failed: ") || !strings.Contains(reason, "rewind picker was open") {
				t.Errorf("picker reason = %q; want \"the send failed: \" and the picker's message", reason)
			}
			delete(reasons, "picker")
			want := map[string]string{"dead": "the strand is not live", "held": "a turn is running", "draft": `the input box holds a draft: "x"`}
			if !reflect.DeepEqual(reasons, want) || len(report.Lines) != 0 || len(p.sends) != 0 {
				t.Errorf("no-line reasons %v, lines %v, sends %v; want %v and nothing sent, the idle-at-pause session included", reasons, report.Lines, p.sends, want)
			}
		}},
		{"a recorded session that reads busy at resume still gets its line", func(t *testing.T) {
			p := newPair("p1", "a")
			p.busy["g-a"] = []bool{true}
			e := newEnv(t, p)
			e.seedLive(hubEntry(e.clock.Now(), recorded("p1", "a")))

			report, err := e.resume("")

			if err != nil || !reflect.DeepEqual(report.Lines, []string{"a"}) || !reflect.DeepEqual(p.sends, []string{"g-a"}) {
				t.Errorf("report %+v, err %v, sends %v; want one line for a, the busy pre-check gone", report, err, p.sends)
			}
		}},
		{"a session two entries cover is interrupted once, moves with no line when the first resumes, and gets its line with the last", func(t *testing.T) {
			p := newPair("p1", "a")
			p.busy["g-a"] = []bool{true}
			p.onInterrupt = func(guid string) { p.busy[guid] = []bool{false} }
			e := newEnv(t, p)
			e.pause("p1", 0)
			e.pause("", 0)
			if len(p.interrupts) != 1 {
				t.Fatalf("interrupts = %v; want the session interrupted once across both pauses", p.interrupts)
			}

			first, err := e.resume("p1")
			if err != nil || !reflect.DeepEqual(first.Moved, []string{"a"}) || len(first.Lines) != 0 || len(p.sends) != 0 {
				t.Fatalf("first resume %+v, err %v, sends %v; want a moved and no line", first, err, p.sends)
			}
			if live := e.record().Live; len(live) != 1 || live[0].Scope != pauserecord.ScopeHub || len(live[0].Sessions) != 1 {
				t.Fatalf("live entries = %+v; want the hub entry owning the session", live)
			}

			last, err := e.resume("")
			if err != nil || !reflect.DeepEqual(last.Lines, []string{"a"}) || !reflect.DeepEqual(p.sends, []string{"g-a"}) {
				t.Errorf("last resume %+v, err %v, sends %v; want one line for a", last, err, p.sends)
			}
		}},
		{"the orch's session is left to the watcher and gets no line", func(t *testing.T) {
			p := newPair("p1")
			e := newEnv(t, p)
			e.seedLive(hubEntry(e.clock.Now(), pauserecord.Session{GUID: "orch-guid", Orch: true}))

			report, err := e.resume("")

			if err != nil || !report.OrchLeftToWatcher || len(report.Lines)+len(report.NoLine) != 0 {
				t.Errorf("report %+v, err %v; want the orch left to its watcher", report, err)
			}
		}},
		{"a slug that only a hub entry covers refuses naming lym tender resume and changes nothing", func(t *testing.T) {
			e := newEnv(t, newPair("p1"))
			e.seedLive(hubEntry(e.clock.Now()))

			_, err := e.resume("p1")

			if err == nil || !strings.Contains(err.Error(), `"lym tender resume"`) {
				t.Fatalf("err = %v; want a refusal naming lym tender resume", err)
			}
			if live := e.record().Live; len(live) != 1 {
				t.Errorf("live entries = %+v; want the hub entry untouched", live)
			}
		}},
		{"a lift by identity lifts the hub entry alone, gives its sessions their line and leaves a slug entry live", func(t *testing.T) {
			p1 := newPair("p1", "a")
			e := newEnv(t, p1, newPair("p2"))
			hub := hubEntry(e.clock.Now(), recorded("p1", "a"), pauserecord.Session{GUID: "orch-guid", Orch: true})
			slug := pauserecord.Entry{Scope: "p2", PausedAt: e.clock.Now(), GraceEnd: e.clock.Now(), Caller: "EXTERNAL", Sessions: []pauserecord.Session{}}
			e.seedLive(hub, slug)

			report, err := Lift(e.deps(), EntryRef{Scope: hub.Scope, Caller: hub.Caller, PausedAt: hub.PausedAt})

			if err != nil || !reflect.DeepEqual(report.Resumed, []string{pauserecord.ScopeHub}) || !reflect.DeepEqual(report.Lines, []string{"a"}) || !report.OrchLeftToWatcher {
				t.Fatalf("report %+v, err %v; want the hub entry lifted, a given its line and the orch left to its watcher", report, err)
			}
			if !reflect.DeepEqual(p1.sends, []string{"g-a"}) {
				t.Errorf("sends = %v; want one line for a", p1.sends)
			}
			if live := e.record().Live; len(live) != 1 || live[0].Scope != "p2" {
				t.Errorf("live entries = %+v; want the p2 entry alone", live)
			}
		}},
		{"a lift whose ref matches no live entry resumes nothing and sends nothing", func(t *testing.T) {
			later := newFakeClock().Now().Add(time.Hour)
			refs := []struct {
				name string
				ref  EntryRef
			}{
				{"an entry no longer live while a later hub entry stands", EntryRef{Scope: pauserecord.ScopeHub, Caller: "EXTERNAL", PausedAt: later.Add(-time.Minute)}},
				{"the live entry's scope and time under another caller", EntryRef{Scope: pauserecord.ScopeHub, Caller: "someone-else", PausedAt: later}},
			}
			for _, tc := range refs {
				p := newPair("p1", "a")
				e := newEnv(t, p)
				e.seedLive(hubEntry(later, recorded("p1", "a")))

				report, err := Lift(e.deps(), tc.ref)

				if err != nil || len(report.Resumed)+len(report.Lines)+len(report.Moved)+len(report.NoLine) != 0 || len(p.sends) != 0 {
					t.Errorf("%s: report %+v, err %v, sends %v; want nothing lifted", tc.name, report, err, p.sends)
				}
				if live := e.record().Live; len(live) != 1 || len(live[0].Sessions) != 1 {
					t.Errorf("%s: live entries = %+v; want the hub entry live with its session", tc.name, live)
				}
			}
		}},
		{"a program's lift of its hub pause leaves the pause live once someone else asked for one too", func(t *testing.T) {
			e := newEnv(t, newPair("p1"))
			var own EntryRef
			_, err := Pause(e.deps(), PauseRequest{Caller: "hibernate", Added: func(entry pauserecord.Entry) error {
				own = EntryRef{Scope: entry.Scope, Caller: entry.Caller, PausedAt: entry.PausedAt}
				return nil
			}})
			if err != nil {
				t.Fatal(err)
			}
			e.pause("", time.Second)

			report, err := Lift(e.deps(), own)

			if err != nil || len(report.Resumed) != 0 || report.TakenBy != "EXTERNAL" {
				t.Errorf("report %+v, err %v; want nothing lifted and the new caller named", report, err)
			}
			if live := e.record().Live; len(live) != 1 {
				t.Errorf("live entries = %+v; want the operator's hub pause", live)
			}
		}},
		{"a send refused by a pause added after the lift claims the session into it, which owns it and gives the session no line now", func(t *testing.T) {
			p := newPair("p1", "a")
			e := newEnv(t, p)
			e.seedLive(hubEntry(e.clock.Now(), recorded("p1", "a")))
			p.onSend = func(string) error {
				addLiveP1(t, e)
				return pausedP1
			}

			report, err := e.resume("")

			if err != nil || !reflect.DeepEqual(report.Moved, []string{"a"}) || len(report.Lines)+len(report.NoLine) != 0 || len(p.sends) != 0 {
				t.Errorf("report %+v, err %v, sends %v; want a moved and no line", report, err, p.sends)
			}
			if got := liveP1Sessions(e); !reflect.DeepEqual(got, []pauserecord.Session{recorded("p1", "a")}) {
				t.Errorf("live p1 sessions = %+v; want a owned by the new entry", got)
			}
		}},
		{"a refusal whose pause ended is sent again and the second send lands", func(t *testing.T) {
			p := newPair("p1", "a")
			e := newEnv(t, p)
			e.seedLive(hubEntry(e.clock.Now(), recorded("p1", "a")))
			refused := false
			p.onSend = func(string) error {
				if refused {
					return nil
				}
				refused = true
				return pausedP1
			}

			report, err := e.resume("")

			if err != nil || !reflect.DeepEqual(report.Lines, []string{"a"}) || len(report.Moved)+len(report.NoLine) != 0 || !reflect.DeepEqual(p.sends, []string{"g-a"}) {
				t.Errorf("report %+v, err %v, sends %v; want a given its line by the second send", report, err, p.sends)
			}
		}},
		{"a second refusal by a newer pause claims the session into it", func(t *testing.T) {
			p := newPair("p1", "a")
			e := newEnv(t, p)
			e.seedLive(hubEntry(e.clock.Now(), recorded("p1", "a")))
			sends := 0
			p.onSend = func(string) error {
				sends++
				if sends == 2 {
					addLiveP1(t, e)
				}
				return pausedP1
			}

			report, err := e.resume("")

			if err != nil || sends != 2 || !reflect.DeepEqual(report.Moved, []string{"a"}) || len(report.Lines)+len(report.NoLine) != 0 {
				t.Errorf("report %+v, err %v, %d sends; want a moved after two sends", report, err, sends)
			}
			if got := liveP1Sessions(e); !reflect.DeepEqual(got, []pauserecord.Session{recorded("p1", "a")}) {
				t.Errorf("live p1 sessions = %+v; want a owned by the newer entry", got)
			}
		}},
		{"two refusals with no pause left name the ended-pause reason and send no third time", func(t *testing.T) {
			p := newPair("p1", "a")
			e := newEnv(t, p)
			e.seedLive(hubEntry(e.clock.Now(), recorded("p1", "a")))
			sends := 0
			p.onSend = func(string) error {
				sends++
				return pausedP1
			}

			report, err := e.resume("")

			want := []SessionNote{{"a", "p1", "the send was held by a pause that has since ended and a second one"}}
			if err != nil || sends != 2 || !reflect.DeepEqual(report.NoLine, want) || len(report.Lines)+len(report.Moved) != 0 {
				t.Errorf("report %+v, err %v, %d sends; want a under no_line with the ended-pause reason after two sends", report, err, sends)
			}
		}},
		{"a refusing entry that already owns the session reports it moved and keeps one copy", func(t *testing.T) {
			p := newPair("p1", "a")
			e := newEnv(t, p)
			e.seedLive(hubEntry(e.clock.Now(), recorded("p1", "a")))
			p.onSend = func(string) error {
				addLiveP1(t, e, recorded("p1", "a"))
				return pausedP1
			}

			report, err := e.resume("")

			if err != nil || !reflect.DeepEqual(report.Moved, []string{"a"}) || len(report.Lines)+len(report.NoLine) != 0 {
				t.Errorf("report %+v, err %v; want a moved", report, err)
			}
			if got := liveP1Sessions(e); !reflect.DeepEqual(got, []pauserecord.Session{recorded("p1", "a")}) {
				t.Errorf("live p1 sessions = %+v; want one copy of a", got)
			}
		}},
		{"a record made undecodable during the send names the claim failure", func(t *testing.T) {
			p := newPair("p1", "a")
			e := newEnv(t, p)
			e.seedLive(hubEntry(e.clock.Now(), recorded("p1", "a")))
			p.onSend = func(string) error {
				if err := os.WriteFile(e.path, []byte("{not json"), 0o644); err != nil {
					t.Error(err)
				}
				return pausedP1
			}

			report, err := e.resume("")

			if err != nil || len(report.NoLine) != 1 || !strings.HasPrefix(report.NoLine[0].Reason, "the send was held by a pause and the claim failed: ") || len(report.Lines)+len(report.Moved) != 0 {
				t.Errorf("report %+v, err %v; want a under no_line with the claim-failed reason", report, err)
			}
		}},
		{"a resume killed before a session got its line leaves that line to the next resume, which repeats no line already given", func(t *testing.T) {
			for _, slug := range []string{"", "p1"} {
				p := newPair("p1", "a", "b")
				e := newEnv(t, p)
				entry := hubEntry(e.clock.Now(), recorded("p1", "a"), recorded("p1", "b"))
				if slug != "" {
					entry.Scope = slug
				}
				e.seedLive(entry)
				p.onSend = func(guid string) error {
					if guid == "g-b" {
						panic("killed")
					}
					return nil
				}
				func() {
					defer func() {
						if recover() == nil {
							t.Errorf("resume(%q) reached its end; want it killed at b's send", slug)
						}
					}()
					_, _ = e.resume(slug)
				}()
				p.onSend = nil

				report, err := e.resume(slug)

				if err != nil || !reflect.DeepEqual(report.Lines, []string{"b"}) || !reflect.DeepEqual(p.sends, []string{"g-a", "g-b"}) {
					t.Errorf("resume(%q) after a kill = %+v, err %v, sends %v; want the line b is still owed and none for a", slug, report, err, p.sends)
				}
				if report, err = e.resume(slug); err != nil || len(report.Lines)+len(report.NoLine) != 0 || len(p.sends) != 2 {
					t.Errorf("a further resume(%q) = %+v, err %v, sends %v; want nothing left to send", slug, report, err, p.sends)
				}
			}
		}},
		{"a prime session a pause recorded gets its line through the prime pair", func(t *testing.T) {
			prime := newPair("", "x")
			e := newEnv(t, newPair("p1"))
			e.prime = prime
			e.seedLive(hubEntry(e.clock.Now(), recorded("", "x")))

			report, err := e.resume("")

			if err != nil || !reflect.DeepEqual(report.Lines, []string{"x"}) || len(report.NoLine) != 0 || !reflect.DeepEqual(prime.sends, []string{"g-x"}) {
				t.Errorf("report %+v, err %v, prime sends %v; want the prime session given its line", report, err, prime.sends)
			}
		}},
		{"resuming nothing succeeds with nothing resumed and spawns nothing", func(t *testing.T) {
			e := newEnv(t, newPair("p1"))
			for _, slug := range []string{"", "p1"} {
				report, err := e.resume(slug)
				if err != nil || len(report.Resumed) != 0 || len(report.Lines) != 0 || len(report.Spawned) != 0 || len(report.SpawnFailed) != 0 {
					t.Errorf("resume(%q) = %+v, %v; want a no-op success", slug, report, err)
				}
			}
			if len(e.pushedPairs) != 0 || e.primePushes != 0 || e.boardSyncs != 0 {
				t.Errorf("spawns = %v, %d, %d; want none", e.pushedPairs, e.primePushes, e.boardSyncs)
			}
		}},
		{"a lifted slug entry spawns that pair's push, the prime records push and the board sync", func(t *testing.T) {
			e := newEnv(t, newPair("p1"), newPair("p2"))
			e.seedLive(pauserecord.Entry{Scope: "p1", PausedAt: e.clock.Now(), GraceEnd: e.clock.Now(), Caller: "EXTERNAL"})

			report, err := e.resume("p1")

			if err != nil || !reflect.DeepEqual(report.Spawned, []string{"pair:p1", "prime-records", "board-sync"}) || len(report.SpawnFailed) != 0 {
				t.Errorf("report %+v, err %v; want pair:p1, prime-records and board-sync spawned", report, err)
			}
			if !reflect.DeepEqual(e.pushedPairs, []string{"p1"}) || e.primePushes != 1 || e.boardSyncs != 1 {
				t.Errorf("spawns = %v, %d, %d; want p1, one prime push and one sync", e.pushedPairs, e.primePushes, e.boardSyncs)
			}
		}},
		{"a lifted hub entry spawns every pair's push but one a live entry covers, one owned elsewhere and one that is gone", func(t *testing.T) {
			e := newEnv(t, newPair("p1"), newPair("p2"), newPair("p3"), newPair("p4"))
			e.owners = []PairOwner{
				{Slug: "p1", Local: true, OwnedHere: true},
				{Slug: "p2", Owner: "other", Local: true},
				{Slug: "p3", Local: true, OwnedHere: true},
				{Slug: "p4", Local: true, OwnedHere: true},
			}
			e.pairs = e.pairs[:3]
			now := e.clock.Now()
			e.seedLive(hubEntry(now), pauserecord.Entry{Scope: "p3", PausedAt: now, GraceEnd: now, Caller: "EXTERNAL"})

			report, err := Lift(e.deps(), EntryRef{Scope: pauserecord.ScopeHub, Caller: "EXTERNAL", PausedAt: now})

			if err != nil || !reflect.DeepEqual(e.pushedPairs, []string{"p1"}) || !reflect.DeepEqual(report.Spawned, []string{"pair:p1", "prime-records", "board-sync"}) {
				t.Errorf("report %+v, err %v, pushed %v; want only p1 pushed", report, err, e.pushedPairs)
			}
		}},
		{"a lifted entry spawns the push of a pair holding commits origin lacks and of no level one", func(t *testing.T) {
			e := newEnv(t, newPair("p1"), newPair("p2"))
			e.pushOwed = map[string]bool{"p2": true}
			e.seedLive(hubEntry(e.clock.Now()))

			report, err := e.resume("")

			if err != nil || !reflect.DeepEqual(e.pushedPairs, []string{"p2"}) || !reflect.DeepEqual(report.Spawned, []string{"pair:p2", "prime-records", "board-sync"}) {
				t.Errorf("report %+v, err %v, pushed %v; want only p2, which is ahead", report, err, e.pushedPairs)
			}
		}},
		{"a failing read of what a pair owes is listed under spawn_failed", func(t *testing.T) {
			e := newEnv(t, newPair("p1"))
			e.pushOwedErr = errors.New("ref unreadable")
			e.seedLive(hubEntry(e.clock.Now()))

			report, err := e.resume("")

			if err != nil || len(e.pushedPairs) != 0 || len(report.SpawnFailed) != 1 || !strings.Contains(report.SpawnFailed[0].Reason, "ref unreadable") {
				t.Errorf("report %+v, err %v, pushed %v; want no pair push and the read error listed", report, err, e.pushedPairs)
			}
		}},
		{"a lifted entry whose pair is gone spawns no pair push", func(t *testing.T) {
			e := newEnv(t, newPair("p1"))
			e.seedLive(pauserecord.Entry{Scope: "gone", PausedAt: e.clock.Now(), GraceEnd: e.clock.Now(), Caller: "EXTERNAL"})

			report, err := e.resume("gone")

			if err != nil || len(e.pushedPairs) != 0 || !reflect.DeepEqual(report.Spawned, []string{"prime-records", "board-sync"}) {
				t.Errorf("report %+v, err %v, pushed %v; want no pair push", report, err, e.pushedPairs)
			}
		}},
		{"a failing pair push is listed under spawn_failed and the lift still succeeds", func(t *testing.T) {
			e := newEnv(t, newPair("p1"))
			e.pushPairErr = errors.New("spawn refused")
			e.seedLive(pauserecord.Entry{Scope: "p1", PausedAt: e.clock.Now(), GraceEnd: e.clock.Now(), Caller: "EXTERNAL"})

			report, err := e.resume("p1")

			want := []SessionNote{{"pair:p1", "p1", "spawn refused"}}
			if err != nil || !reflect.DeepEqual(report.SpawnFailed, want) || !reflect.DeepEqual(report.Resumed, []string{"p1"}) {
				t.Errorf("report %+v, err %v; want the push failure under spawn_failed and p1 resumed", report, err)
			}
		}},
		{"a push the seam skips on purpose is listed neither as spawned nor as failed", func(t *testing.T) {
			e := newEnv(t, newPair("p1"))
			e.pushPairErr = ErrSpawnSkipped
			e.seedLive(pauserecord.Entry{Scope: "p1", PausedAt: e.clock.Now(), GraceEnd: e.clock.Now(), Caller: "EXTERNAL"})

			report, err := e.resume("p1")

			if err != nil || !reflect.DeepEqual(report.Spawned, []string{"prime-records", "board-sync"}) || len(report.SpawnFailed) != 0 {
				t.Errorf("report %+v, err %v; want the skipped pair push in neither list", report, err)
			}
		}},
		{"an owners error spawns no pair push and is listed under spawn_failed", func(t *testing.T) {
			e := newEnv(t, newPair("p1"))
			e.ownersErr = errors.New("board unreadable")
			e.seedLive(hubEntry(e.clock.Now()))

			report, err := e.resume("")

			if err != nil || len(e.pushedPairs) != 0 || len(report.SpawnFailed) != 1 || !strings.Contains(report.SpawnFailed[0].Reason, "board unreadable") {
				t.Errorf("report %+v, err %v, pushed %v; want no pair push and the owners error listed", report, err, e.pushedPairs)
			}
		}},
		{"a wait verdict refuses with nothing lifted and no intent cleared", func(t *testing.T) {
			e := newEnv(t, newPair("p1"))
			e.seedLive(pauserecord.Entry{Scope: "p1", PausedAt: e.clock.Now(), GraceEnd: e.clock.Now(), Caller: "EXTERNAL"})
			cleared := 0
			wait := runfsm.Verdict{Answer: runfsm.AnswerWait, Reason: runfsm.ReasonHeld, HoldMachine: "oslo"}

			_, err := Resume(e.deps(), ResumeRequest{
				Slug:    "p1",
				Verdict: func() (runfsm.Verdict, error) { return wait, nil },
				Clear:   func() error { cleared++; return nil },
			})

			if err == nil || !strings.Contains(err.Error(), "an adopt on machine oslo holds the hub") {
				t.Errorf("err = %v; want the verdict's refusal", err)
			}
			if live := e.record().Live; len(live) != 1 || cleared != 0 {
				t.Errorf("live entries %+v, Clear calls %d; want the entry live and no Clear", live, cleared)
			}
		}},
		{"a hub-wide resume under a standing hold lifts the hub entry and leaves every bolt-hold entry standing", func(t *testing.T) {
			e := newEnv(t, newPair("p1"), newPair("p2"))
			e.boltHold = &BoltHoldState{Standing: true, Machine: "oslo"}
			now := e.clock.Now()
			e.seedLive(hubEntry(now), pauserecord.Entry{Scope: "p1", PausedAt: now, GraceEnd: now, Caller: pauserecord.BoltHoldCaller, Machine: "oslo"})

			report, err := e.resume("")

			if err != nil || !reflect.DeepEqual(report.Resumed, []string{pauserecord.ScopeHub}) {
				t.Errorf("report %+v, err %v; want the hub entry resumed alone", report, err)
			}
			if live := e.record().Live; len(live) != 1 || live[0].Scope != "p1" || live[0].Caller != pauserecord.BoltHoldCaller {
				t.Errorf("live entries = %+v; want the bolt-hold entry of p1 standing", live)
			}
		}},
		{"a resume of a slug only a bolt-hold entry covers refuses naming the hold's machine, with nothing lifted and no intent cleared", func(t *testing.T) {
			e := newEnv(t, newPair("p1"))
			e.boltHold = &BoltHoldState{Standing: true, Machine: "oslo"}
			e.seedLive(pauserecord.Entry{Scope: "p1", PausedAt: e.clock.Now(), GraceEnd: e.clock.Now(), Caller: pauserecord.BoltHoldCaller, Machine: "oslo"})
			cleared := 0

			_, err := Resume(e.deps(), ResumeRequest{
				Slug:    "p1",
				Verdict: func() (runfsm.Verdict, error) { return runfsm.Verdict{Answer: runfsm.AnswerAct}, nil },
				Clear:   func() error { cleared++; return nil },
			})

			want := "tender: p1 is held by an adopt on machine oslo; way forward: wait for that adopt's hold to clear, " +
				"and the worktree's dobby lifts its entry at its next tick (with no dobby running, run lym beam start); " +
				"an entry carrying a hold reason becomes a hold instead, which \"lym tender resume p1\" lifts once the adopt's hold has cleared; " +
				"if machine oslo has stopped, ask the operator"
			if err == nil || err.Error() != want {
				t.Errorf("err = %v; want %q", err, want)
			}
			if live := e.record().Live; len(live) != 1 || cleared != 0 {
				t.Errorf("live entries %+v, Clear calls %d; want the entry live and no Clear", live, cleared)
			}
		}},
		{"a slug entry of another caller lifted under a standing hold is replaced by a bolt-hold entry that keeps its session with no line", func(t *testing.T) {
			p := newPair("p1", "a")
			e := newEnv(t, p)
			e.boltHold = &BoltHoldState{Standing: true, Machine: "oslo"}
			now := e.clock.Now()
			e.seedLive(pauserecord.Entry{Scope: "p1", PausedAt: now, GraceEnd: now, Caller: "EXTERNAL", Sessions: []pauserecord.Session{recorded("p1", "a")}})

			report, err := e.resume("p1")

			if err != nil || !reflect.DeepEqual(report.Resumed, []string{"p1"}) || !reflect.DeepEqual(report.Moved, []string{"a"}) || len(report.Lines) != 0 || len(p.sends) != 0 {
				t.Errorf("report %+v, err %v, sends %v; want p1 resumed with a moved and no line", report, err, p.sends)
			}
			live := e.record().Live
			if len(live) != 1 || live[0].Scope != "p1" || live[0].Caller != pauserecord.BoltHoldCaller || live[0].Machine != "oslo" ||
				!reflect.DeepEqual(live[0].Sessions, []pauserecord.Session{recorded("p1", "a")}) {
				t.Errorf("live entries = %+v; want one bolt-hold entry of p1 for oslo owning the session", live)
			}
		}},
		{"the hold's fix task is lifted with no bolt-hold entry in its place", func(t *testing.T) {
			p := newPair("p1", "a")
			e := newEnv(t, p)
			e.boltHold = &BoltHoldState{Standing: true, Machine: "oslo", FixTask: "p1"}
			now := e.clock.Now()
			e.seedLive(pauserecord.Entry{Scope: "p1", PausedAt: now, GraceEnd: now, Caller: "EXTERNAL", Sessions: []pauserecord.Session{recorded("p1", "a")}})

			report, err := e.resume("p1")

			if err != nil || !reflect.DeepEqual(report.Lines, []string{"a"}) || len(e.record().Live) != 0 {
				t.Errorf("report %+v, err %v, live %+v; want a given its line and no entry left", report, err, e.record().Live)
			}
		}},
		{"a bolt-hold entry whose hold no longer stands is lifted like any other entry", func(t *testing.T) {
			p := newPair("p1", "a")
			e := newEnv(t, p)
			e.boltHold = &BoltHoldState{}
			now := e.clock.Now()
			e.seedLive(pauserecord.Entry{Scope: "p1", PausedAt: now, GraceEnd: now, Caller: pauserecord.BoltHoldCaller, Machine: "oslo", Sessions: []pauserecord.Session{recorded("p1", "a")}})

			report, err := e.resume("p1")

			if err != nil || !reflect.DeepEqual(report.Resumed, []string{"p1"}) || !reflect.DeepEqual(report.Lines, []string{"a"}) || len(e.record().Live) != 0 {
				t.Errorf("report %+v, err %v, live %+v; want p1 lifted with a given its line", report, err, e.record().Live)
			}
		}},
		{"a resume with no slug lifts the other entries and leaves a hold entry live, and a resume naming its slug lifts it", func(t *testing.T) {
			e := newEnv(t, newPair("p1"), newPair("p2"))
			now := e.clock.Now()
			e.seedLive(
				pauserecord.Entry{Scope: "p1", PausedAt: now, GraceEnd: now, Caller: "EXTERNAL", HoldReason: "waits on review"},
				pauserecord.Entry{Scope: "p2", PausedAt: now, GraceEnd: now, Caller: "EXTERNAL"},
			)

			report, err := e.resume("")

			if err != nil || !reflect.DeepEqual(report.Resumed, []string{"p2"}) {
				t.Errorf("report %+v, err %v; want p2 resumed alone", report, err)
			}
			live := e.record().Live
			if len(live) != 1 || live[0].Scope != "p1" || live[0].HoldReason != "waits on review" {
				t.Fatalf("live entries = %+v; want the hold entry of p1 standing", live)
			}

			report, err = e.resume("p1")

			if err != nil || !reflect.DeepEqual(report.Resumed, []string{"p1"}) || len(e.record().Live) != 0 {
				t.Errorf("report %+v, err %v, live %+v; want p1 lifted and nothing live", report, err, e.record().Live)
			}
		}},
		{"a resume for a landed entry lifts only a hold that waits for that entry", func(t *testing.T) {
			e := newEnv(t, newPair("p1"))
			now := e.clock.Now()
			e.seedLive(pauserecord.Entry{
				Scope: "p1", PausedAt: now, GraceEnd: now, Caller: "EXTERNAL", HoldReason: "waits", HoldLift: pauserecord.HoldLift{Landed: "second"},
			})
			cleared := 0
			for _, tc := range []struct {
				landed      string
				wantResumed []string
				wantCleared int
			}{{"first", nil, 0}, {"second", []string{"p1"}, 1}} {
				report, err := Resume(e.deps(), ResumeRequest{Slug: "p1", Landed: tc.landed, Clear: func() error { cleared++; return nil }})

				if err != nil || !slices.Equal(report.Resumed, tc.wantResumed) || cleared != tc.wantCleared {
					t.Errorf("landed %s: resumed %v, intents cleared %d, err %v; want %v and %d", tc.landed, report.Resumed, cleared, err, tc.wantResumed, tc.wantCleared)
				}
			}
		}},
		{"a resume with no slug clears the intents of the runs it lifts and keeps the entry whose intent cannot be cleared", func(t *testing.T) {
			e := newEnv(t)
			now := e.clock.Now()
			entry := func(scope, hold string) pauserecord.Entry {
				return pauserecord.Entry{Scope: scope, PausedAt: now, GraceEnd: now, Caller: "EXTERNAL", HoldReason: hold}
			}
			e.seedLive(hubEntry(now), entry("owned", ""), entry("no-intent", ""), entry("away", ""), entry("waiting", ""), entry("failing", ""), entry("held", "waits on review"))
			verdicts := map[string]runfsm.Verdict{
				"owned":   {Answer: runfsm.AnswerAct},
				"away":    {Answer: runfsm.AnswerHandOver, Reason: runfsm.ReasonOwnedElsewhere, Owner: "oslo", AdoptSubject: "away"},
				"waiting": {Answer: runfsm.AnswerWait, Reason: runfsm.ReasonCodeTip},
				"failing": {Answer: runfsm.AnswerAct},
			}
			var cleared []string

			report, err := Resume(e.deps(), ResumeRequest{IntentOf: func(slug string) RunIntent {
				return RunIntent{
					Stands:  func() (bool, error) { return slug != "no-intent", nil },
					Verdict: func() (runfsm.Verdict, error) { return verdicts[slug], nil },
					Clear: func() error {
						if slug == "failing" {
							return errors.New("boom")
						}
						cleared = append(cleared, slug)
						return nil
					},
				}
			}})

			if want := []string{pauserecord.ScopeHub, "owned", "no-intent", "away"}; err != nil || !reflect.DeepEqual(report.Resumed, want) {
				t.Errorf("resumed %v, err %v; want %v", report.Resumed, err, want)
			}
			if !reflect.DeepEqual(cleared, []string{"owned"}) {
				t.Errorf("intents cleared = %v; want that of the run this machine owns alone", cleared)
			}
			var kept, live []string
			for _, note := range report.Kept {
				kept = append(kept, note.Slug)
			}
			for _, standing := range e.record().Live {
				live = append(live, standing.Scope)
			}
			if !reflect.DeepEqual(kept, []string{"waiting", "failing"}) || !reflect.DeepEqual(live, []string{"waiting", "failing", "held"}) {
				t.Errorf("kept %v, live %v; want the two runs whose intent stands kept, and the hold live beside them", kept, live)
			}
		}},
		{"a failed hold reading refuses with nothing lifted and no intent cleared", func(t *testing.T) {
			e := newEnv(t, newPair("p1"))
			e.boltHoldErr = errors.New("board unreadable")
			e.seedLive(pauserecord.Entry{Scope: "p1", PausedAt: e.clock.Now(), GraceEnd: e.clock.Now(), Caller: "EXTERNAL"})
			cleared := 0

			_, err := Resume(e.deps(), ResumeRequest{Slug: "p1", Clear: func() error { cleared++; return nil }})

			if !errors.Is(err, e.boltHoldErr) || !strings.Contains(err.Error(), "way forward: fix the cause") {
				t.Errorf("err = %v; want the hold reading's error with its way forward", err)
			}
			if live := e.record().Live; len(live) != 1 || cleared != 0 {
				t.Errorf("live entries %+v, Clear calls %d; want the entry live and no Clear", live, cleared)
			}
		}},
		{"an adopt hold that lands after a hub-wide resume starts keeps the bolt-hold entry its adopt wrote", func(t *testing.T) {
			e := newEnv(t, newPair("p2"))
			e.boltHold = &BoltHoldState{}
			now := e.clock.Now()
			e.seedLive(hubEntry(now))
			// adoptLands makes an adopt land before the lift: its hold stands and the bolt-hold entry of p2 is written.
			adoptLands := func() error {
				*e.boltHold = BoltHoldState{Standing: true, Machine: "oslo"}
				e.seedLive(hubEntry(now), pauserecord.Entry{Scope: "p2", PausedAt: now, GraceEnd: now, Caller: pauserecord.BoltHoldCaller, Machine: "oslo"})
				return nil
			}

			report, err := Resume(e.deps(), ResumeRequest{Clear: adoptLands})

			if err != nil || !reflect.DeepEqual(report.Resumed, []string{pauserecord.ScopeHub}) || len(e.pushedPairs) != 0 {
				t.Errorf("report %+v, err %v, pushed %v; want the hub entry resumed alone and no pair pushed", report, err, e.pushedPairs)
			}
			if live := e.record().Live; len(live) != 1 || live[0].Scope != "p2" || live[0].Caller != pauserecord.BoltHoldCaller {
				t.Errorf("live entries = %+v; want the bolt-hold entry of p2 standing", live)
			}
		}},
		{"an adopt hold that lands after a slug resume starts refuses the slug's bolt-hold entry, leaving it live", func(t *testing.T) {
			e := newEnv(t, newPair("p1", "a"))
			e.boltHold = &BoltHoldState{}
			now := e.clock.Now()
			e.seedLive(pauserecord.Entry{Scope: "p1", PausedAt: now, GraceEnd: now, Caller: pauserecord.BoltHoldCaller, Machine: "oslo", Sessions: []pauserecord.Session{recorded("p1", "a")}})
			adoptLands := func() error {
				*e.boltHold = BoltHoldState{Standing: true, Machine: "oslo"}
				return nil
			}

			_, err := Resume(e.deps(), ResumeRequest{Slug: "p1", Clear: adoptLands})

			if err == nil || !strings.Contains(err.Error(), "tender: p1 is held by an adopt on machine oslo") {
				t.Errorf("err = %v; want the bolt-hold refusal naming oslo", err)
			}
			if live := e.record().Live; len(live) != 1 || live[0].Scope != "p1" || live[0].Caller != pauserecord.BoltHoldCaller {
				t.Errorf("live entries = %+v; want the bolt-hold entry of p1 standing", live)
			}
		}},
		{"a landed terminal verdict lifts the slug's entry, with Clear called before the lift", func(t *testing.T) {
			e := newEnv(t, newPair("p1"))
			e.seedLive(pauserecord.Entry{Scope: "p1", PausedAt: e.clock.Now(), GraceEnd: e.clock.Now(), Caller: "EXTERNAL"})
			liveAtClear := -1
			landed := runfsm.Verdict{Answer: runfsm.AnswerWait, Reason: runfsm.ReasonTerminal, State: runfsm.Landed}

			report, err := Resume(e.deps(), ResumeRequest{
				Slug:    "p1",
				Verdict: func() (runfsm.Verdict, error) { return landed, nil },
				Clear:   func() error { liveAtClear = len(e.record().Live); return nil },
			})

			if err != nil || !reflect.DeepEqual(report.Resumed, []string{"p1"}) || liveAtClear != 1 {
				t.Errorf("report %+v, err %v, live entries at Clear %d; want p1 lifted after a Clear that saw it live", report, err, liveAtClear)
			}
		}},
		{"a Clear error refuses with nothing lifted and its way forward", func(t *testing.T) {
			e := newEnv(t, newPair("p1"))
			e.seedLive(pauserecord.Entry{Scope: "p1", PausedAt: e.clock.Now(), GraceEnd: e.clock.Now(), Caller: "EXTERNAL"})
			boom := errors.New("boom")

			_, err := Resume(e.deps(), ResumeRequest{Slug: "p1", Clear: func() error { return boom }})

			if !errors.Is(err, boom) || !strings.Contains(err.Error(), `fix the cause, then run "lym tender resume p1" again`) {
				t.Errorf("err = %v; want the wrapped error with its way forward", err)
			}
			if live := e.record().Live; len(live) != 1 {
				t.Errorf("live entries = %+v; want the entry still live", live)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, tt.run)
	}
}

func TestRevive(t *testing.T) {
	tiergate.Require(t, 0)
	stalled := shuttleengine.SessionState{Name: shuttleengine.SessionIdleStalled, Cause: shuttleengine.SessionCauseAPIError}
	strands := func(notes []SessionNote) []string {
		names := []string{}
		for _, note := range notes {
			names = append(names, note.Strand)
		}
		return names
	}
	revive := func(t *testing.T, e *env, slug string) ReviveReport {
		t.Helper()
		report, err := Revive(e.deps(), ReviveRequest{Slug: slug})
		if err != nil {
			t.Fatal(err)
		}
		return report
	}

	tests := []struct {
		name string
		run  func(t *testing.T)
	}{
		{"nothing stalled lists nothing, reports no orch and sends nothing", func(t *testing.T) {
			p := newPair("p1")
			e := newEnv(t, p)

			report := revive(t, e, "")

			empty := len(report.Sent)+len(report.SentNoTurnStart)+len(report.NotLanded)+len(report.Paused)+len(report.Skipped)+len(report.Refused)+len(report.Stopped) == 0
			if !empty || report.Sent == nil || report.Stopped == nil || len(report.Orchs) != 0 || len(p.conditioned) != 0 {
				t.Errorf("report %+v, sent to %v; want every list empty, no orch part and nothing sent", report, p.conditioned)
			}
		}},
		{"only a session stalled on an api error is sent the line", func(t *testing.T) {
			p := newPair("p1", "a", "b", "c", "d")
			p.states["g-a"] = stalled
			p.states["g-b"] = shuttleengine.SessionState{Name: shuttleengine.SessionBusy, Cause: shuttleengine.SessionCauseTurn}
			p.states["g-d"] = shuttleengine.SessionState{Name: shuttleengine.SessionIdleStalled, Cause: shuttleengine.SessionCauseInterrupt}
			e := newEnv(t, p)

			report := revive(t, e, "")

			if !reflect.DeepEqual(report.Sent, []string{"a"}) || !reflect.DeepEqual(strands(report.Skipped), []string{"b", "c", "d"}) || !reflect.DeepEqual(p.conditioned, []string{"g-a"}) {
				t.Errorf("report %+v, sent to %v; want a sent and b, c and d skipped with one send", report, p.conditioned)
			}
			if report.Skipped[0].Reason != "busy (turn)" {
				t.Errorf("b's skip reason = %q; want the state read", report.Skipped[0].Reason)
			}
		}},
		{"a skipped session that stands stopped is listed with the way out, and a busy, finished, covered or orch one is not", func(t *testing.T) {
			p := newPair("p1", "writer", "asker", "fresh", "reviewer", "busy", "done", "lym:p1:orch")
			p.states["g-reviewer"] = shuttleengine.SessionState{Name: shuttleengine.SessionAsking, Cause: shuttleengine.SessionCauseAwaitingInput}
			waiting := shuttleengine.SessionState{Name: shuttleengine.SessionIdleStalled, Cause: shuttleengine.SessionCauseNoOutput}
			p.states["g-writer"], p.states["g-lym:p1:orch"] = waiting, waiting
			p.states["g-asker"] = shuttleengine.SessionState{Name: shuttleengine.SessionAsking, Cause: shuttleengine.SessionCauseAsk}
			p.states["g-busy"] = shuttleengine.SessionState{Name: shuttleengine.SessionBusy, Cause: shuttleengine.SessionCauseTurn}
			covered := newPair("p2", "held")
			covered.states["g-held"] = waiting
			e := newEnv(t, p, covered)
			now := e.clock.Now()
			e.seedLive(pauserecord.Entry{Scope: "p2", PausedAt: now, GraceEnd: now, Caller: "EXTERNAL"})
			p.states["g-fresh"] = shuttleengine.SessionState{Name: shuttleengine.SessionAsking, Cause: shuttleengine.SessionCauseAsk, Since: now.Add(-30 * time.Second)}

			report := revive(t, e, "")

			mayEnd := "the dialog may end by itself; if it still stands at " + now.Add(2*time.Minute).Format(time.RFC3339) + ", the operator answers it in its pane"
			waitsOnAnswer := "a question it mailed is answered with `lym creel post --reply <id> \"<text>\"`; anything else the operator answers in its pane"
			want := []StoppedSession{
				{Strand: "writer", Slug: "p1", Reason: "idle-stalled (no-output), which is no API-error stall", WayOut: "answer the question it waits on, or tell it to carry on, with `lym creel post writer \"<text>\"`"},
				{Strand: "asker", Slug: "p1", Reason: "asking (ask), which is no API-error stall", WayOut: waitsOnAnswer},
				{Strand: "fresh", Slug: "p1", Reason: "asking (ask), which is no API-error stall", WayOut: mayEnd},
				{Strand: "reviewer", Slug: "p1", Reason: "asking (awaiting-input), which is no API-error stall", WayOut: waitsOnAnswer},
			}
			if !reflect.DeepEqual(report.Stopped, want) || len(p.conditioned)+len(covered.conditioned) != 0 {
				t.Errorf("stopped = %+v, sent to %v and %v; want %+v and nothing sent", report.Stopped, p.conditioned, covered.conditioned, want)
			}
		}},
		{"a pair with no reed session is skipped and the other pairs are still revived", func(t *testing.T) {
			gone := newPair("p1")
			gone.sessionsErr = errNoReedSession
			p := newPair("p2", "b")
			p.states["g-b"] = stalled
			e := newEnv(t, gone, p)

			report := revive(t, e, "")

			wantSkipped := []SessionNote{{Slug: "p1", Reason: "no reed session, so no running turn: " + errNoReedSession.Error()}}
			if !reflect.DeepEqual(report.Skipped, wantSkipped) || !reflect.DeepEqual(report.Sent, []string{"b"}) || !reflect.DeepEqual(p.conditioned, []string{"g-b"}) {
				t.Errorf("report %+v, sent to %v; want p1 skipped for no reed session and b sent", report, p.conditioned)
			}
		}},
		{"a session a live entry covers is reported paused and sent nothing", func(t *testing.T) {
			p := newPair("p1", "a")
			p.states["g-a"] = stalled
			e := newEnv(t, p)
			now := e.clock.Now()
			e.seedLive(pauserecord.Entry{Scope: "p1", PausedAt: now, GraceEnd: now, Caller: "EXTERNAL"})

			report := revive(t, e, "")

			if !reflect.DeepEqual(strands(report.Paused), []string{"a"}) || len(p.conditioned) != 0 {
				t.Errorf("report %+v, sent to %v; want a paused and nothing sent", report, p.conditioned)
			}
		}},
		{"the send holds the record lock, so a pause added meanwhile waits and then interrupts the started turn", func(t *testing.T) {
			p := newPair("p1", "a")
			p.states["g-a"] = stalled
			e := newEnv(t, p)
			done := make(chan struct{})
			var pauseErr error
			p.onConditioned = func(string) {
				held, acquired, err := lock.TryAcquireWriteLock(e.path + ".lock")
				if err != nil {
					t.Errorf("TryAcquireWriteLock: %v", err)
				}
				if acquired {
					_ = held.Release()
					t.Errorf("the record lock was free during the conditioned send")
				}
				p.mu.Lock()
				p.busy["g-a"] = []bool{true}
				p.mu.Unlock()
				go func() {
					defer close(done)
					_, pauseErr = Pause(e.deps(), PauseRequest{})
				}()
			}

			report := revive(t, e, "")
			<-done

			if pauseErr != nil || !reflect.DeepEqual(report.Sent, []string{"a"}) {
				t.Fatalf("pause error %v, report %+v; want a sent and the pause to succeed", pauseErr, report)
			}
			live := e.record().Live
			if len(live) != 1 || len(live[0].Sessions) != 1 || live[0].Sessions[0].GUID != "g-a" || len(p.interrupts) == 0 {
				t.Errorf("live entries %+v, interrupts %v; want the pause's entry to record a and interrupt it", live, p.interrupts)
			}
		}},
		{"a line that landed with no turn start seen is reported as such", func(t *testing.T) {
			p := newPair("p1", "a")
			p.states["g-a"] = stalled
			p.noTurnStart["g-a"] = true
			e := newEnv(t, p)

			report := revive(t, e, "")

			if !reflect.DeepEqual(report.SentNoTurnStart, []string{"a"}) || len(report.Sent) != 0 {
				t.Errorf("report %+v; want a under sent_no_turn_start only", report)
			}
		}},
		{"a refused or unlanded send is reported with its reason and sent once", func(t *testing.T) {
			p := newPair("p1", "a", "b")
			p.states["g-a"], p.states["g-b"] = stalled, stalled
			p.conditionedErr["g-a"] = &shuttleengine.SessionBusyError{Reason: "the input box holds a draft", Draft: true, Err: shuttleengine.ErrSessionBusy}
			p.conditionedErr["g-b"] = fmt.Errorf("%w: strand g-b: the text stayed in the box", shuttleengine.ErrSubmissionNotLanded)
			e := newEnv(t, p)

			report := revive(t, e, "")

			if len(report.Refused) != 1 || report.Refused[0].Strand != "a" || report.Refused[0].Reason != "the input box holds a draft" {
				t.Errorf("refused = %+v; want a with the guard's reason", report.Refused)
			}
			if len(report.NotLanded) != 1 || report.NotLanded[0].Strand != "b" || !strings.Contains(report.NotLanded[0].Reason, "the text stayed in the box") {
				t.Errorf("not landed = %+v; want b with its reason", report.NotLanded)
			}
			wayOut := "clear the text in its pane's input box, then run `lym tender revive p1`"
			wantStopped := []StoppedSession{
				{Strand: "a", Slug: "p1", Reason: "the input box holds a draft", WayOut: wayOut},
				{Strand: "b", Slug: "p1", Reason: p.conditionedErr["g-b"].Error(), WayOut: wayOut},
			}
			if !reflect.DeepEqual(report.Stopped, wantStopped) {
				t.Errorf("stopped = %+v; want %+v", report.Stopped, wantStopped)
			}
			if !reflect.DeepEqual(p.conditioned, []string{"g-a", "g-b"}) {
				t.Errorf("sent to %v; want each session once", p.conditioned)
			}
		}},
		{"the way out of a refused send follows its cause", func(t *testing.T) {
			p := newPair("p1", "foreign", "merged", "picker", "nobox", "gate")
			for _, strand := range []string{"foreign", "merged", "picker", "nobox", "gate"} {
				p.states["g-"+strand] = stalled
			}
			p.conditionedErr["g-foreign"] = shuttleengine.ErrForeignBoxText
			p.conditionedErr["g-merged"] = shuttleengine.ErrSentTextInDraft
			p.conditionedErr["g-picker"] = shuttleengine.ErrRewindPickerOpen
			p.conditionedErr["g-nobox"] = &shuttleengine.SessionBusyError{Reason: "no input box", NoInputBox: true, Err: shuttleengine.ErrSessionBusy}
			p.conditionedErr["g-gate"] = &shuttleengine.SessionBusyError{Reason: "the run's gate is evaluating", Err: shuttleengine.ErrSessionBusy}
			e := newEnv(t, p)

			report := revive(t, e, "")

			got := []string{}
			for _, stop := range report.Stopped {
				got = append(got, stop.WayOut)
			}
			clearBox := "clear the text in its pane's input box, then run `lym tender revive p1`"
			closeMenu := "close the menu open in its pane, then run `lym tender revive p1`"
			want := []string{clearBox, clearBox, closeMenu, closeMenu, "wait for or clear the cause the reason names, then run `lym tender revive p1`"}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("ways out = %q; want %q", got, want)
			}
		}},
		{"a session that turned busy before the send is skipped, and a second revive sends nothing", func(t *testing.T) {
			p := newPair("p1", "a")
			p.states["g-a"] = stalled
			p.conditionedErr["g-a"] = fmt.Errorf("%w: strand g-a reads busy", shuttleengine.ErrSendConditionUnmet)
			e := newEnv(t, p)

			first := revive(t, e, "")

			if !reflect.DeepEqual(strands(first.Skipped), []string{"a"}) || len(p.conditioned) != 1 {
				t.Fatalf("first revive %+v, sent to %v; want a skipped after one send", first, p.conditioned)
			}
			p.states["g-a"] = shuttleengine.SessionState{Name: shuttleengine.SessionIdleDone, Cause: shuttleengine.SessionCauseDone}

			second := revive(t, e, "")

			if !reflect.DeepEqual(strands(second.Skipped), []string{"a"}) || len(p.conditioned) != 1 {
				t.Errorf("second revive %+v, sent to %v; want a skipped and no further send", second, p.conditioned)
			}
		}},
		{"a failed state reading refuses the session and sends nothing", func(t *testing.T) {
			p := newPair("p1", "a")
			p.stateErr["g-a"] = errors.New("events unreadable")
			e := newEnv(t, p)

			report := revive(t, e, "")

			if len(report.Refused) != 1 || !strings.Contains(report.Refused[0].Reason, "events unreadable") || len(p.conditioned) != 0 {
				t.Errorf("report %+v, sent to %v; want a refused with the error and nothing sent", report, p.conditioned)
			}
		}},
		{"a stalled orch gets one inject, a revive while it has no outcome injects nothing, and no other prime session is read or reported", func(t *testing.T) {
			prime := newPair("prime", "orch", "other")
			prime.states["g-orch"], prime.states["g-other"] = stalled, stalled
			e := newEnv(t, newPair("p1"))
			e.prime, e.orchStrand = prime, "g-orch"

			first := revive(t, e, "")
			if len(first.Orchs) != 1 || first.Orchs[0].Strand != primeOrchName || first.Orchs[0].Result != "injected" || first.Orchs[0].InjectID != 1 || !reflect.DeepEqual(e.creel.injected(), []string{ReviveLine}) {
				t.Errorf("orch part %+v, injected %v; want one injected line with id 1", first.Orchs, e.creel.injected())
			}
			if len(prime.conditioned) != 0 || len(first.Sent)+len(first.Skipped)+len(first.Refused) != 0 {
				t.Errorf("prime sent to %v, report %+v; want no prime session sent to or reported", prime.conditioned, first)
			}

			if again := revive(t, e, ""); len(again.Orchs) != 1 || again.Orchs[0].Result != "pending" || len(e.creel.injected()) != 1 {
				t.Errorf("orch part %+v, injected %v; want pending and no second inject", again.Orchs, e.creel.injected())
			}
			if slugScope := revive(t, e, "p1"); len(slugScope.Orchs) != 0 {
				t.Errorf("orch part %+v for a slug revive; want none", slugScope.Orchs)
			}

			e.creel.settle()
			if settled := revive(t, e, ""); len(settled.Orchs) != 1 || settled.Orchs[0].Result != "injected" || settled.Orchs[0].InjectID != 2 || len(e.creel.injected()) != 2 {
				t.Errorf("orch part %+v, injected %v; want a second inject with id 2 once the first had an outcome", settled.Orchs, e.creel.injected())
			}

			e.creel.settle()
			e.seedLive(hubEntry(e.clock.Now()))
			if covered := revive(t, e, ""); len(covered.Orchs) != 1 || covered.Orchs[0].Result != "paused" || len(e.creel.injected()) != 2 {
				t.Errorf("orch part %+v, injected %v; want paused and nothing injected under a hub entry", covered.Orchs, e.creel.injected())
			}
		}},
		{"a stalled beam orch is revived beside a healthy prime orch, and both are reported", func(t *testing.T) {
			prime := newPair("prime", "orch")
			prime.states["g-orch"] = shuttleengine.SessionState{Name: shuttleengine.SessionBusy, Cause: shuttleengine.SessionCauseTurn}
			beam := &beamOrch{strand: "g-beam", name: "lym:b:orch", pair: newPair("b", "orch")}
			beam.pair.states["g-beam"] = stalled
			e := newEnv(t, newPair("p1"))
			e.prime, e.orchStrand = prime, "g-orch"
			e.beamOrchs = []*beamOrch{beam}

			report := revive(t, e, "")

			want := []OrchRevive{
				{Strand: primeOrchName, Result: "skipped", Reason: "busy (turn)"},
				{Strand: "lym:b:orch", Result: "injected", InjectID: 1},
			}
			if !reflect.DeepEqual(report.Orchs, want) || len(e.creel.injected()) != 0 || !reflect.DeepEqual(beam.creel.injected(), []string{ReviveLine}) {
				t.Errorf("orch part %+v, prime injected %v, beam injected %v; want %+v with only the beam injected", report.Orchs, e.creel.injected(), beam.creel.injected(), want)
			}
		}},
		{"an orch that reads another state is skipped with the state and nothing is injected", func(t *testing.T) {
			prime := newPair("prime", "orch")
			prime.states["g-orch"] = shuttleengine.SessionState{Name: shuttleengine.SessionBusy, Cause: shuttleengine.SessionCauseTurn}
			e := newEnv(t, newPair("p1"))
			e.prime, e.orchStrand = prime, "g-orch"

			report := revive(t, e, "")

			if len(report.Orchs) != 1 || report.Orchs[0].Result != "skipped" || report.Orchs[0].Reason != "busy (turn)" || len(e.creel.injected()) != 0 {
				t.Errorf("orch part %+v, injected %v; want skipped with the state read and nothing injected", report.Orchs, e.creel.injected())
			}
		}},
		{"two concurrent revives over a stalled orch inject exactly once", func(t *testing.T) {
			prime := newPair("prime", "orch")
			prime.states["g-orch"] = stalled
			e := newEnv(t, newPair("p1"))
			e.prime, e.orchStrand = prime, "g-orch"

			const revives = 2
			results := make([]string, revives)
			var wg sync.WaitGroup
			for i := range revives {
				wg.Add(1)
				go func() {
					defer wg.Done()
					report, err := Revive(e.deps(), ReviveRequest{})
					if err != nil || len(report.Orchs) != 1 {
						t.Errorf("Revive() = %+v, %v; want an orch part", report, err)
						return
					}
					results[i] = report.Orchs[0].Result
				}()
			}
			wg.Wait()

			if got := e.creel.injected(); len(got) != 1 {
				t.Errorf("injected %v; want exactly one inject", got)
			}
			slices.Sort(results)
			if !reflect.DeepEqual(results, []string{"injected", "pending"}) {
				t.Errorf("results = %v; want one injected and one pending", results)
			}
		}},
		{"a failed pending lookup or inject is returned naming the orch revive, and the lookup's failure injects nothing", func(t *testing.T) {
			prime := newPair("prime", "orch")
			prime.states["g-orch"] = stalled
			e := newEnv(t, newPair("p1"))
			e.prime, e.orchStrand = prime, "g-orch"

			e.creel.pendingErr = errors.New("creel unreachable")
			if _, err := Revive(e.deps(), ReviveRequest{}); err == nil || !strings.Contains(err.Error(), "revive: look up the orch's revive inject") || !strings.Contains(err.Error(), "creel unreachable") || len(e.creel.injected()) != 0 {
				t.Errorf("Revive() error = %v, injected %v; want the lookup failure and nothing injected", err, e.creel.injected())
			}

			e.creel.pendingErr, e.creel.injectErr = nil, errors.New("creel refused")
			if _, err := Revive(e.deps(), ReviveRequest{}); err == nil || !strings.Contains(err.Error(), "revive: inject the orch's carry-on line") || !strings.Contains(err.Error(), "creel refused") {
				t.Errorf("Revive() error = %v; want the inject failure", err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, tt.run)
	}
}

func TestStatus(t *testing.T) {
	tiergate.Require(t, 0)
	p := newPair("p1", "a")
	e := newEnv(t, p)
	base := e.clock.Now()
	e.seedLive(hubEntry(base, recorded("p1", "a")))
	e.netOps = []pauserecord.NetOp{{Op: "push", Strand: "x", Slug: "p1", UnderParentLock: true}, {Op: "fetch", Strand: "y", Slug: "p2"}}
	e.locks = []parentlock.Entry{{
		Record:  parentlock.Record{Branch: "main", Owner: parentlock.Owner{Slug: "p1"}},
		Waiters: []parentlock.Ticket{{Owner: parentlock.Owner{Slug: "p2"}, QueuedAt: base}},
	}}
	before, err := os.ReadFile(e.path)
	if err != nil {
		t.Fatal(err)
	}

	report, err := Status(e.deps())

	if err != nil {
		t.Fatal(err)
	}
	if len(report.Live) != 1 || report.Live[0].Scope != pauserecord.ScopeHub {
		t.Errorf("live = %+v; want the hub entry", report.Live)
	}
	wantNet := []NetOpReport{{Op: "push", Strand: "x", Slug: "p1", UnderParentLock: true}, {Op: "fetch", Strand: "y", Slug: "p2"}}
	if !reflect.DeepEqual(report.NetOps, wantNet) {
		t.Errorf("net ops = %+v; want %+v with the parent-lock one marked", report.NetOps, wantNet)
	}
	if len(report.Holds.Held) != 1 || len(report.Holds.Waiting) != 1 {
		t.Errorf("holds = %+v; want the held branch and the waiter", report.Holds)
	}
	after, err := os.ReadFile(e.path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) || len(p.interrupts)+len(p.sends) != 0 {
		t.Errorf("status changed the record or touched a session")
	}

	read := func(t *testing.T, e *env) StatusReport {
		t.Helper()
		report, err := Status(e.deps())
		if err != nil {
			t.Fatal(err)
		}
		return report
	}

	t.Run("sessions list every pair and the prime with state, cause, since and paused", func(t *testing.T) {
		p1, p2, prime := newPair("p1", "a"), newPair("p2", "b"), newPair("prime", "orch")
		since := newFakeClock().Now()
		p1.states["g-a"] = shuttleengine.SessionState{Name: shuttleengine.SessionBusy, Cause: shuttleengine.SessionCauseTurn}
		p2.states["g-b"] = shuttleengine.SessionState{Name: shuttleengine.SessionIdleStalled, Cause: shuttleengine.SessionCauseAPIError, Since: since}
		e := newEnv(t, p1, p2)
		e.prime = prime
		e.seedLive(pauserecord.Entry{Scope: "p1", PausedAt: since, GraceEnd: since, Caller: "EXTERNAL"})

		want := []SessionStatus{
			{Slug: "p1", Strand: "a", State: "busy", Cause: "turn", Paused: true},
			{Slug: "p2", Strand: "b", State: "idle-stalled", Cause: "api-error", Since: since.Format(time.RFC3339)},
			{Slug: "prime", Strand: "orch", State: "idle-done", Cause: "done", Prime: true},
		}
		if got := read(t, e).Sessions; !reflect.DeepEqual(got, want) {
			t.Errorf("sessions under a slug entry = %+v; want %+v", got, want)
		}

		e.seedLive(hubEntry(since))
		for _, session := range read(t, e).Sessions {
			if !session.Paused {
				t.Errorf("session %+v under a hub entry; want it paused, the prime's included", session)
			}
		}
	})

	t.Run("a pair and a prime with no reed session are skipped and the other pairs still read", func(t *testing.T) {
		gone, p2, prime := newPair("p1"), newPair("p2", "b"), newPair("prime")
		gone.sessionsErr, prime.sessionsErr = errNoReedSession, errNoReedSession
		e := newEnv(t, gone, p2)
		e.prime = prime

		report := read(t, e)

		reason := "no reed session, so no running turn: " + errNoReedSession.Error()
		wantSkipped := []SessionNote{{Slug: "p1", Reason: reason}, {Slug: "prime", Reason: reason}}
		if !reflect.DeepEqual(report.Skipped, wantSkipped) {
			t.Errorf("skipped = %+v; want %+v", report.Skipped, wantSkipped)
		}
		wantSessions := []SessionStatus{{Slug: "p2", Strand: "b", State: "idle-done", Cause: "done"}}
		if !reflect.DeepEqual(report.Sessions, wantSessions) {
			t.Errorf("sessions = %+v; want %+v", report.Sessions, wantSessions)
		}
	})

	t.Run("a sessions error other than no reed session fails the status and lists the pair under no skipped", func(t *testing.T) {
		broken := newPair("p1")
		broken.sessionsErr = errSessionsRead
		e := newEnv(t, broken)

		report, err := Status(e.deps())

		if !errors.Is(err, errSessionsRead) || len(report.Skipped) != 0 {
			t.Errorf("Status() = %+v, %v; want the sessions error and nothing skipped", report, err)
		}
	})

	t.Run("a session busy on background work lists the kind of each outstanding task", func(t *testing.T) {
		p := newPair("p1", "a")
		p.states["g-a"] = shuttleengine.SessionState{
			Name:  shuttleengine.SessionBusy,
			Cause: shuttleengine.SessionCauseBackground,
			Outstanding: []shuttleengine.BackgroundTask{
				{Kind: shuttleengine.BackgroundShell, ID: "s1"},
				{Kind: shuttleengine.BackgroundFork, ID: "f1"},
			},
		}
		e := newEnv(t, p)
		e.seedLive(hubEntry(e.clock.Now()))

		sessions := read(t, e).Sessions

		if len(sessions) != 1 || !reflect.DeepEqual(sessions[0].Background, []string{"shell", "fork"}) {
			t.Errorf("sessions = %+v; want one session with background shell and fork", sessions)
		}
	})

	t.Run("stale processes keep a replaced lym inside the hub and nothing else", func(t *testing.T) {
		e := newEnv(t)
		e.hubPath = "/home/u/hub"
		e.executable = "/home/u/go/bin/lym"
		listed := func(pid int, exe, cwd string) proc.Process {
			return proc.Process{PID: pid, StartTime: "t" + fmt.Sprint(pid), Exe: exe, Cwd: cwd, Argv: []string{"lym", "orch", "watch"}}
		}
		e.processes = []proc.Process{
			listed(1, "/home/u/go/bin/lym (deleted)", "/home/u/hub/prime"),
			listed(2, "/home/u/hub/x/.dev-bin/lym (deleted)", "/home/u/hub"),
			listed(3, "/home/u/go/bin/lym", "/home/u/hub"),
			listed(4, "/home/u/go/bin/other (deleted)", "/home/u/hub"),
			listed(5, "/home/u/go/bin/lym (deleted)", "/home/u/hub-other"),
			listed(6, "/home/u/go/bin/lym (deleted)", "/home/u"),
			listed(7, "/home/u/go/bin/lym (deleted)", "/home/u/hub/gone (deleted)"),
		}

		report := read(t, e)

		var pids []int
		for _, process := range report.Stale.Processes {
			pids = append(pids, process.PID)
		}
		if !report.Stale.Supported || !reflect.DeepEqual(pids, []int{1, 2, 7}) {
			t.Errorf("stale = %+v; want pids 1, 2 and 7 on a supported platform", report.Stale)
		}
		if first := report.Stale.Processes[0]; first.StartTime != "t1" || !reflect.DeepEqual(first.Argv, []string{"lym", "orch", "watch"}) {
			t.Errorf("first stale process = %+v; want its start time and argv", first)
		}
	})

	t.Run("a failed reading is reported in its own part and the rest still reads", func(t *testing.T) {
		p := newPair("p1", "a", "b")
		p.stateErr["g-b"] = errors.New("events unreadable")
		e := newEnv(t, p)
		e.seedLive(hubEntry(e.clock.Now()))
		e.processErr = errors.New("proc is gone")

		report := read(t, e)

		if len(report.Sessions) != 2 || report.Sessions[1].State != "unknown" || report.Sessions[1].Cause != "events unreadable" || report.Sessions[0].State != "idle-done" {
			t.Errorf("sessions = %+v; want a read and b unknown with the error as its cause", report.Sessions)
		}
		if report.Stale.Error != "proc is gone" || !report.Stale.Supported || len(report.Stale.Processes) != 0 || len(report.Live) != 1 {
			t.Errorf("stale = %+v, live = %+v; want the error reported and the live entry still read", report.Stale, report.Live)
		}
	})

	t.Run("an unsupported process reading marks the part unsupported", func(t *testing.T) {
		e := newEnv(t, newPair("p1", "a"))
		e.seedLive(hubEntry(e.clock.Now()))
		e.processErr = fmt.Errorf("proc: %w", errors.ErrUnsupported)

		report := read(t, e)

		if report.Stale.Supported || report.Stale.Error != "" || len(report.Stale.Processes) != 0 || len(report.Sessions) != 1 || len(report.Live) != 1 {
			t.Errorf("report = %+v; want the stale part unsupported with no error and sessions and live entries read", report)
		}
	})

	t.Run("the owners part carries the seam's answer, and a failed seam leaves the rest of the report intact", func(t *testing.T) {
		answer := []PairOwner{{Slug: "p1", Owner: "laptop", Local: true}, {Slug: "p2", Owner: "desktop", OwnedHere: false}, {Slug: "p3", Owner: "here", Local: true, OwnedHere: true}}
		tests := []struct {
			name      string
			owners    func() ([]PairOwner, error)
			want      []PairOwner
			wantError string
		}{
			{"Answer", func() ([]PairOwner, error) { return answer, nil }, answer, ""},
			{"NilSeam", nil, []PairOwner{}, ""},
			{"SeamError", func() ([]PairOwner, error) { return nil, errors.New("board unreadable") }, []PairOwner{}, "board unreadable"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				e := newEnv(t, newPair("p1", "a"))
				e.seedLive(hubEntry(e.clock.Now()))
				deps := e.deps()
				deps.Owners = tt.owners

				report, err := Status(deps)

				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(report.Owners, tt.want) || report.OwnersError != tt.wantError {
					t.Errorf("owners = %+v, error = %q; want %+v, %q", report.Owners, report.OwnersError, tt.want, tt.wantError)
				}
				if len(report.Sessions) != 1 || len(report.Live) != 1 {
					t.Errorf("report = %+v; want sessions and live entries still read", report)
				}
			})
		}
	})

	t.Run("the processes part lists each registered process and marks the orphans", func(t *testing.T) {
		registeredAt := newFakeClock().Now().Add(-90 * time.Second)
		record := func(pid int, role string) runproc.Record {
			return runproc.Record{PID: pid, Role: role, RegisteredAt: registeredAt}
		}
		listed := func(pid int, cwd string) proc.Process { return proc.Process{PID: pid, Cwd: cwd} }
		tests := []struct {
			name      string
			runProcs  map[string][]runproc.Record
			worktrees []string
			processes []proc.Process
			want      map[int]bool
		}{
			{"SlugWithRegisteredWorktreeIsKept", map[string][]runproc.Record{"gone": {record(10, runproc.RoleLoop)}}, []string{"/hub/gone"}, nil, map[int]bool{10: false}},
			{"SlugWithNoWorktreeAndNoBattenIsOrphan", map[string][]runproc.Record{"gone": {record(10, runproc.RoleLoop)}}, []string{"/hub/other"}, nil, map[int]bool{10: true}},
			{"SlugWithLiveBattenIsKept", map[string][]runproc.Record{"gone": {record(10, runproc.RoleLoop), record(11, runproc.RoleBatten)}}, nil, nil, map[int]bool{10: false, 11: false}},
			{"RecordWorkingInsideAWorktreeIsKept", map[string][]runproc.Record{"gone": {record(10, runproc.RoleLoop), record(11, runproc.RoleDriver)}}, []string{"/hub/other"}, []proc.Process{listed(10, "/hub/other/sub"), listed(11, "/elsewhere")}, map[int]bool{10: false, 11: true}},
			{"HubOwnerIsNeverOrphan", map[string][]runproc.Record{runproc.HubOwner: {record(10, runproc.RoleSync)}}, nil, nil, map[int]bool{10: false}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				e := newEnv(t)
				e.runProcs, e.worktrees, e.processes, e.executable = tt.runProcs, tt.worktrees, tt.processes, "/bin/lym"

				report := read(t, e).Processes

				got := map[int]bool{}
				for _, owned := range report.Owned {
					got[owned.PID] = owned.Orphan
					if owned.AgeSeconds != 90 {
						t.Errorf("process %+v; want age 90 seconds", owned)
					}
				}
				if !reflect.DeepEqual(got, tt.want) || report.Error != "" {
					t.Errorf("orphans = %v, error = %q; want %v", got, report.Error, tt.want)
				}
			})
		}

		e := newEnv(t)
		e.runProcs = map[string][]runproc.Record{"b": {record(2, runproc.RoleLoop)}, "a": {record(1, runproc.RoleDriver)}}
		e.worktrees = []string{"/hub/a", "/hub/b"}
		want := []OwnedProcess{{Owner: "a", Role: runproc.RoleDriver, PID: 1, AgeSeconds: 90}, {Owner: "b", Role: runproc.RoleLoop, PID: 2, AgeSeconds: 90}}
		if got := read(t, e).Processes.Owned; !reflect.DeepEqual(got, want) {
			t.Errorf("owned = %+v; want %+v in owner order with owner, role, pid and age", got, want)
		}
	})

	t.Run("a failed record or worktree reading lands in the processes error and the rest stands", func(t *testing.T) {
		registeredAt := newFakeClock().Now()
		runProcs := map[string][]runproc.Record{"gone": {{PID: 10, Role: runproc.RoleLoop, RegisteredAt: registeredAt}}}
		tests := []struct {
			name         string
			runProcs     map[string][]runproc.Record
			runProcsErr  error
			worktreesErr error
			wantOwned    int
			wantError    string
		}{
			{"RunProcsFails", runProcs, errors.New("record unreadable"), nil, 0, "record unreadable"},
			{"WorktreesFail", runProcs, nil, errors.New("git unreadable"), 1, "git unreadable"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				e := newEnv(t, newPair("p1", "a"))
				e.seedLive(hubEntry(e.clock.Now()))
				e.runProcs, e.runProcsErr, e.worktreesErr = tt.runProcs, tt.runProcsErr, tt.worktreesErr

				report := read(t, e)

				if report.Processes.Error != tt.wantError || len(report.Processes.Owned) != tt.wantOwned {
					t.Errorf("processes = %+v; want error %q and %d owned", report.Processes, tt.wantError, tt.wantOwned)
				}
				for _, owned := range report.Processes.Owned {
					if owned.Orphan {
						t.Errorf("process %+v read as an orphan with the worktrees unread", owned)
					}
				}
				if len(report.Sessions) != 1 || len(report.Live) != 1 {
					t.Errorf("report = %+v; want sessions and live entries still read", report)
				}
			})
		}
	})

	t.Run("unregistered lym processes are those in a deleted hub directory outside every worktree that no record owns", func(t *testing.T) {
		e := newEnv(t)
		e.hubPath = "/home/u/hub"
		e.executable = "/home/u/go/bin/lym"
		e.worktrees = []string{"/home/u/hub/live"}
		e.runProcs = map[string][]runproc.Record{"p": {{PID: 4, Role: runproc.RoleLoop, RegisteredAt: e.clock.Now()}}}
		listed := func(pid int, exe, cwd string) proc.Process {
			return proc.Process{PID: pid, StartTime: "t" + fmt.Sprint(pid), Exe: exe, Cwd: cwd, Argv: []string{"lym", "x"}}
		}
		const lym = "/home/u/go/bin/lym"
		e.processes = []proc.Process{
			listed(1, lym, "/home/u/hub/gone (deleted)"),
			listed(2, lym, "/home/u/hub/live/sub (deleted)"),
			listed(3, lym, "/home/u/other (deleted)"),
			listed(4, lym, "/home/u/hub/gone (deleted)"),
			listed(5, lym+" (deleted)", "/home/u/hub/gone (deleted)"),
			listed(6, lym, "/home/u/hub/live"),
			listed(7, "/usr/bin/other", "/home/u/hub/gone (deleted)"),
		}

		report := read(t, e).Processes

		var pids []int
		for _, process := range report.Unregistered {
			pids = append(pids, process.PID)
		}
		if !report.UnregisteredSupported || !reflect.DeepEqual(pids, []int{1}) {
			t.Errorf("unregistered = %+v; want only pid 1 on a supported platform", report)
		}
	})

	t.Run("an unsupported process reading keeps the owned list and marks the unregistered part unsupported", func(t *testing.T) {
		e := newEnv(t)
		e.runProcs = map[string][]runproc.Record{"p": {{PID: 4, Role: runproc.RoleLoop, RegisteredAt: e.clock.Now()}}}
		e.processErr = fmt.Errorf("proc: %w", errors.ErrUnsupported)

		report := read(t, e).Processes

		if report.UnregisteredSupported || report.Error != "" || len(report.Owned) != 1 || len(report.Unregistered) != 0 {
			t.Errorf("processes = %+v; want the owned record listed, unregistered unsupported and no error", report)
		}
	})

	t.Run("an empty hub reads empty lists, not nil", func(t *testing.T) {
		report := read(t, newEnv(t))

		if report.Live == nil || report.Sessions == nil || report.Stale.Processes == nil || !report.Stale.Supported {
			t.Errorf("report = %+v; want empty non-nil lists and a supported stale part", report)
		}
		if len(report.Live)+len(report.Sessions)+len(report.Stale.Processes) != 0 {
			t.Errorf("report = %+v; want nothing listed", report)
		}
	})
}
