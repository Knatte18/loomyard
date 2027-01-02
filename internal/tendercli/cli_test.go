// cli_test.go drives the cobra commands `lym tender pause`, `status`, `resume` and `revive`, and the network gate.
// It also covers the catch-up's pause entries from run intents and the pair runner's pause geometry.
// Tests are ordered flows, and none calls t.Parallel: each sets the strand-name variable or reads the process-wide gate.

package tendercli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/creelconfig"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/tenderengine"
	"github.com/Knatte18/loomyard/internal/testkit/creelfake"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxrec"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

const pairSlug = hubforge.TemplatePairSlug

// verb runs a pause-module command in cwd and returns its decoded envelope and exit code.
func verb(t *testing.T, command *cobra.Command, cwd string, args ...string) (envelope.Envelope, int) {
	t.Helper()
	var out bytes.Buffer
	code := clihelp.ExecuteIn(command, cwd, &out, args)
	return envelope.Decode(t, out.String()), code
}

// newHub returns a copy of a hub anchored at its root, with the one pair pairSlug.
func newHub(t *testing.T) *hubforge.Hub {
	t.Helper()
	return hubforge.CopyHub(t, hubforge.Shape{Anchor: ".", Pairs: []string{pairSlug}})
}

// liveEntries reads the hub's pause record and returns its live and resumed entries.
func liveEntries(t *testing.T, h *hubforge.Hub) (live, resumed []pauserecord.Entry) {
	t.Helper()
	geometry, err := hubgeom.PauseGeometry(h.Location)
	if err != nil {
		t.Fatal(err)
	}
	record, err := pauserecord.Read(geometry.RecordPath)
	if err != nil {
		t.Fatal(err)
	}
	return record.Live, record.Resumed
}

// setLiveEntries replaces the live entries of the hub's pause record with entries.
func setLiveEntries(t *testing.T, h *hubforge.Hub, entries ...pauserecord.Entry) {
	t.Helper()
	geometry, err := hubgeom.PauseGeometry(h.Location)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pauserecord.Update(geometry.RecordPath, time.Now(), func(record *pauserecord.Record) error {
		record.Live = entries
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// writeBattenRecord writes content as the batten record of slug on the hub's prime.
func writeBattenRecord(t *testing.T, h *hubforge.Hub, slug, content string) {
	t.Helper()
	statusPath := shedrun.StatusFile(h.Location, slug)
	if err := os.MkdirAll(filepath.Dir(statusPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statusPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

const (
	pausedWithIntent = `{"state":"paused","current_producer":"Run-Shed","pause_intent":{"by":"orch","at":"2026-11-15T09:00:00Z"}}`
	pausedNoIntent   = `{"state":"paused","current_producer":"Run-Shed"}`
)

// report returns the object env holds under key.
func report(t *testing.T, env envelope.Envelope, key string) map[string]any {
	t.Helper()
	body, ok := env.Raw[key].(map[string]any)
	if !ok {
		t.Fatalf("envelope %v has no %q object", env.Raw, key)
	}
	return body
}

// startParentOrch records a prime orch strand for the hub and returns the strand's name.
// It also runs a mail daemon in process.
// No session runs for the strand, so it reads not live and a posted mail waits in the mail log.
func startParentOrch(t *testing.T, h *hubforge.Hub) string {
	t.Helper()
	root, err := lymtemp.ProcessRoot()
	if err != nil {
		t.Fatal(err)
	}
	geometry, err := hubgeom.CreelGeometry(h.Path, root.Path())
	if err != nil {
		t.Fatal(err)
	}
	if err := hubgeom.MakeCreelSocketDir(geometry.SocketPath); err != nil {
		t.Fatal(err)
	}
	receiver := geometry.Shortname + ":orch-held"
	if err := orchengine.SaveState(orchcli.PrimePaths(h.Location), orchengine.State{Phase: orchengine.PhaseIdle, Strand: "g1"}); err != nil {
		t.Fatal(err)
	}
	reedState := &reedengine.ReedState{Strands: []reedengine.Strand{{GUID: "g1", Name: receiver}}}
	if err := reedengine.SaveState(filepath.Join(h.Location.AnchorPath(), lymdirs.DotLymDirName), reedState); err != nil {
		t.Fatal(err)
	}
	reedGeometry, err := hubgeom.ReedGeometry(h.Location)
	if err != nil {
		t.Fatal(err)
	}
	delivery := creelcli.NewHubDelivery(h.Path, tmuxrec.PlayOutside(t, "session-not-started", reedGeometry.SessionName))
	epoch := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)

	ready := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- creelengine.Run(ctx, creelengine.Options{
			Geometry: geometry, Delivery: delivery, Clock: creelfake.NewClock(epoch), PollClock: creelfake.NewClock(epoch),
			ParentPID: proc.ParentPID, Ready: func() { close(ready) },
		})
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("the creel daemon ended before it listened: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the creel daemon did not listen")
	}
	return receiver
}

// unlandedPair is the hub's task pair with one session stalled on an API error whose carry-on line does not land.
type unlandedPair struct{ shuttlePair }

func (unlandedPair) Slug() string { return pairSlug }

func (unlandedPair) Sessions() ([]tenderengine.SessionInfo, error) {
	return []tenderengine.SessionInfo{{Strand: "lym:task:writer", GUID: "g-writer", Slug: pairSlug}}, nil
}

func (unlandedPair) State(string) (shuttleengine.SessionState, error) {
	return shuttleengine.SessionState{Name: shuttleengine.SessionIdleStalled, Cause: shuttleengine.SessionCauseAPIError}, nil
}

func (unlandedPair) SendConditioned(string, string, shuttleengine.SendCondition) (bool, error) {
	return false, fmt.Errorf("%w: the text stayed in the box"+shuttleengine.PaneTailLabel+"\npane text", shuttleengine.ErrSubmissionNotLanded)
}

func TestPauseResumeAndRevive_WriteLiftRefuseAndTellOverTheHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Setenv(agentname.StrandNameEnv, "")
	h := newHub(t)
	prime := h.PrimeWorktree()
	pairWorktree := h.PairCodeWorktree(pairSlug)

	// A pair's runner reads the hub's pause record with no slug of its own,
	// so each send judges its target by the target's strand name.
	pairLocation, err := lymcwd.ResolveWorktree(pairWorktree)
	if err != nil {
		t.Fatal(err)
	}
	pairGeometry, err := hubgeom.PauseGeometry(pairLocation)
	if err != nil {
		t.Fatal(err)
	}
	shuttle, err := newShuttlePair(pairLocation)
	if err != nil {
		t.Fatalf("newShuttlePair() = %v", err)
	}
	if got, want := shuttle.runner.PauseGeometry(), (pauserecord.Geometry{RecordPath: pairGeometry.RecordPath}); got != want {
		t.Errorf("runner PauseGeometry() = %+v; want %+v, the hub's record path with no slug", got, want)
	}

	// A pause of a slug whose entry stands answers already_paused and keeps the entry,
	// and --hold gives it the reason.
	seeded := pauserecord.Entry{Scope: pairSlug, Caller: agentname.External, PausedAt: time.Unix(1000, 0)}
	setLiveEntries(t, h, seeded)
	alreadyPaused, code := verb(t, Command(), prime, "pause", pairSlug)
	if !alreadyPaused.OK || code != 0 || report(t, alreadyPaused, "pause")["already_paused"] != true {
		t.Errorf("pause of an already paused slug: ok=%v code=%d raw=%v; want already_paused", alreadyPaused.OK, code, alreadyPaused.Raw)
	}
	if live, _ := liveEntries(t, h); len(live) != 1 || live[0].Caller != seeded.Caller || !live[0].PausedAt.Equal(seeded.PausedAt) {
		t.Errorf("live entries = %+v; want the seeded entry unchanged", live)
	}
	held, code := verb(t, Command(), prime, "pause", pairSlug, "--hold", "waits on review")
	if !held.OK || code != 0 {
		t.Fatalf("pause --hold: ok=%v code=%d error=%q", held.OK, code, held.Error)
	}
	if live, _ := liveEntries(t, h); len(live) != 1 || live[0].HoldReason != "waits on review" {
		t.Errorf("live entries after pause --hold = %+v; want the entry carrying the hold reason", live)
	}

	// lym's own pause of a pair writes one entry under the default caller, however often it runs.
	setLiveEntries(t, h)
	for range 2 {
		if err := PausePair(h.Location, pairSlug, "origin moved the run's branch"); err != nil {
			t.Fatalf("PausePair() error = %v", err)
		}
	}
	if live, _ := liveEntries(t, h); len(live) != 1 || live[0].Scope != pairSlug || live[0].Caller != agentname.External ||
		live[0].LymReason != "origin moved the run's branch" {
		t.Errorf("live entries after PausePair = %+v; want one entry of the pair under the default caller, carrying the reason", live)
	}

	// The pair's held verb shows that entry with its reason, and ends once the entry is lifted.
	var heldOut bytes.Buffer
	heldCode := make(chan int, 1)
	go func() { heldCode <- clihelp.ExecuteIn(Command(), pairWorktree, &heldOut, []string{"held"}) }()
	select {
	case code := <-heldCode:
		t.Fatalf("held ended with code %d while the entry stood: %s", code, heldOut.String())
	case <-time.After(500 * time.Millisecond):
	}
	setLiveEntries(t, h)
	select {
	case code := <-heldCode:
		if got := heldOut.String(); code != 0 || !strings.Contains(got, "(origin moved the run's branch)") || !strings.Contains(got, `"ok":true`) {
			t.Errorf("held = code %d, output %q; want the reason and an ok envelope", code, got)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("held did not end after the entry was lifted")
	}

	first, code := verb(t, Command(), prime, "pause")
	if !first.OK || code != 0 {
		t.Fatalf("pause: ok=%v code=%d error=%q", first.OK, code, first.Error)
	}
	body := report(t, first, "pause")
	for _, list := range []string{"interrupted", "no_running_turn", "turn_not_shown", "background", "still_busy", "net_ops", "go_producers"} {
		items, isArray := body[list].([]any)
		if !isArray || len(items) != 0 {
			t.Errorf("pause %s = %v; want an empty array with nothing running", list, body[list])
		}
	}
	if live, _ := liveEntries(t, h); len(live) != 1 || live[0].Scope != pauserecord.ScopeHub || live[0].Caller != "EXTERNAL" {
		t.Fatalf("live entries = %+v; want one hub entry from an external caller", live)
	}

	again, _ := verb(t, Command(), prime, "pause")
	if report(t, again, "pause")["already_paused"] != true {
		t.Errorf("repeated pause = %v; want already_paused", again.Raw)
	}
	if live, _ := liveEntries(t, h); len(live) != 1 {
		t.Errorf("live entries after a repeat = %d; want 1", len(live))
	}

	liveBefore, _ := liveEntries(t, h)
	status, code := verb(t, Command(), pairWorktree, "status")
	if !status.OK || code != 0 {
		t.Fatalf("status: ok=%v error=%q", status.OK, status.Error)
	}
	if entries, _ := report(t, status, "status")["live"].([]any); len(entries) != 1 {
		t.Errorf("status live = %v; want the one entry", entries)
	}
	if sessions, isArray := report(t, status, "status")["sessions"].([]any); !isArray || len(sessions) != 0 {
		t.Errorf("status sessions = %v; want an empty array with no agents running", report(t, status, "status")["sessions"])
	}
	if stale, _ := report(t, status, "status")["stale"].(map[string]any); stale["supported"] != true {
		t.Errorf("status stale = %v; want supported true", stale)
	}
	if liveAfter, _ := liveEntries(t, h); len(liveAfter) != 1 || !liveAfter[0].PausedAt.Equal(liveBefore[0].PausedAt) {
		t.Errorf("status changed the record: %+v then %+v", liveBefore, liveAfter)
	}

	removedFlag, code := verb(t, Command(), prime, "pause", "--status")
	if removedFlag.OK || code == 0 {
		t.Errorf("pause --status: ok=%v; want a refusal as an unknown flag", removedFlag.OK)
	}
	if live, _ := liveEntries(t, h); len(live) != 1 {
		t.Errorf("live entries after the refused pause --status = %d; want 1", len(live))
	}

	unknown, code := verb(t, Command(), prime, "pause", "no-such-pair")
	if unknown.OK || code == 0 || !strings.Contains(unknown.Error, pairSlug) {
		t.Errorf("unknown slug: ok=%v error=%q; want a refusal listing %q", unknown.OK, unknown.Error, pairSlug)
	}
	nothingStalled, code := verb(t, Command(), prime, "revive")
	if !nothingStalled.OK || code != 0 {
		t.Fatalf("revive: ok=%v error=%q", nothingStalled.OK, nothingStalled.Error)
	}
	if sent, isArray := report(t, nothingStalled, "revive")["sent"].([]any); !isArray || len(sent) != 0 {
		t.Errorf("revive sent = %v; want an empty array with nothing stalled", report(t, nothingStalled, "revive")["sent"])
	}
	unknownRevive, code := verb(t, Command(), prime, "revive", "no-such-pair")
	if unknownRevive.OK || code == 0 || !strings.Contains(unknownRevive.Error, pairSlug) {
		t.Errorf("revive unknown slug: ok=%v error=%q; want a refusal listing %q", unknownRevive.OK, unknownRevive.Error, pairSlug)
	}
	badGrace, code := verb(t, Command(), prime, "pause", "--grace", "61")
	if badGrace.OK || code == 0 || !strings.Contains(badGrace.Error, "0 to 60") {
		t.Errorf("--grace 61: ok=%v error=%q; want a refusal naming the range", badGrace.OK, badGrace.Error)
	}

	slugResume, code := verb(t, Command(), prime, "resume", pairSlug)
	if slugResume.OK || code == 0 || !strings.Contains(slugResume.Error, `"lym tender resume"`) {
		t.Errorf("resume <slug> under a hub entry: ok=%v error=%q; want a refusal naming lym tender resume", slugResume.OK, slugResume.Error)
	}

	// A fresh resolution from another worktree still sees the entry on disk.
	resumed, code := verb(t, Command(), pairWorktree, "resume")
	if !resumed.OK || code != 0 {
		t.Fatalf("resume: ok=%v error=%q", resumed.OK, resumed.Error)
	}
	if items, _ := report(t, resumed, "resume")["resumed"].([]any); len(items) != 1 {
		t.Errorf("resume resumed = %v; want the hub entry", items)
	}
	if live, done := liveEntries(t, h); len(live) != 0 || len(done) != 1 {
		t.Errorf("record after resume: live %+v, resumed %+v; want the entry moved", live, done)
	}
	nothing, _ := verb(t, Command(), prime, "resume")
	if items, _ := report(t, nothing, "resume")["resumed"].([]any); !nothing.OK || len(items) != 0 {
		t.Errorf("second resume = %v; want nothing resumed", nothing.Raw)
	}

	// A slug with no batten record: the pause writes and commits no intent.
	recordsHead := func() string { return strings.TrimSpace(gitkit.Git(t, h.PrimeRecords(), "rev-parse", "HEAD")) }
	headBefore := recordsHead()
	if noRecord, code := verb(t, Command(), prime, "pause", pairSlug); !noRecord.OK || code != 0 {
		t.Fatalf("pause of a slug with no batten record: ok=%v error=%q", noRecord.OK, noRecord.Error)
	}
	if headAfter := recordsHead(); headAfter != headBefore {
		t.Errorf("records HEAD after pausing a slug with no batten record = %s; want %s unchanged", headAfter, headBefore)
	}
	if lifted, _ := verb(t, Command(), prime, "resume", pairSlug); !lifted.OK {
		t.Fatalf("resume of a slug with no batten record: %q", lifted.Error)
	}

	// A slug the Bolt records as owned by another machine, with no pair here, is refused naming that machine.
	board, err := boardengine.OpenHub(h.Path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := board.UpsertTask(map[string]any{"slug": "away", "kind": "project", "labels": []string{"bug"}, "recipe": boardengine.ProjectRecipe}); err != nil {
		t.Fatal(err)
	}
	if _, err := boardengine.SetOwners(h.BoardDir(), boardengine.OwnerRequest{Machine: "other-box", Slugs: []string{"away"}, Beam: true}); err != nil {
		t.Fatal(err)
	}
	away, code := verb(t, Command(), prime, "pause", "away")
	if away.OK || code == 0 || !strings.Contains(away.Error, "machine other-box") || !strings.Contains(away.Error, "lym adopt away") {
		t.Errorf("pause of a run another machine owns: ok=%v error=%q; want a refusal naming the machine", away.OK, away.Error)
	}
	if live, _ := liveEntries(t, h); len(live) != 0 {
		t.Errorf("live entries after the refused pause = %+v; want none", live)
	}
	awayResume, code := verb(t, Command(), prime, "resume", "away")
	if awayResume.OK || code == 0 || !strings.Contains(awayResume.Error, "machine other-box") || !strings.Contains(awayResume.Error, "lym adopt away") {
		t.Errorf("resume of a run another machine owns: ok=%v error=%q; want a refusal naming the machine and the adopt", awayResume.OK, awayResume.Error)
	}

	// A batten-paused run: the pause commits the intent on the prime's records side,
	// and a resume with no slug commits it cleared.
	writeBattenRecord(t, h, pairSlug, pausedNoIntent)
	committedIntent := func() *shedengine.PauseIntent {
		data, found, err := fabricengine.CommittedAnchoredFile(h.Location, shedrun.StatusRel(h.Location, pairSlug))
		if err != nil || !found {
			t.Fatalf("CommittedAnchoredFile() = found %v, %v; want the committed batten record", found, err)
		}
		status, err := shedengine.ParseStatusTolerant(data)
		if err != nil {
			t.Fatal(err)
		}
		return status.PauseIntent
	}
	// The push is synchronous, so origin's records branch holds the intent's commit once the verb returns.
	recordsBranch := gitkit.Git(t, h.PrimeRecords(), "rev-parse", "--abbrev-ref", "HEAD")
	originHoldsLocalHead := func(wantSubject string) {
		t.Helper()
		originRef := "refs/heads/" + recordsBranch
		if origin, head := gitkit.RevParse(t, h.RecordsBare, originRef), gitkit.RevParse(t, h.PrimeRecords(), "HEAD"); origin != head {
			t.Errorf("origin's records branch = %s; want the local head %s", origin, head)
		}
		if subject := gitkit.Git(t, h.RecordsBare, "log", "-1", "--format=%s", originRef); subject != wantSubject {
			t.Errorf("origin's records branch tip subject = %q; want %q", subject, wantSubject)
		}
	}
	if paused, code := verb(t, Command(), prime, "pause", pairSlug); !paused.OK || code != 0 {
		t.Fatalf("pause of a run with a batten record: ok=%v error=%q", paused.OK, paused.Error)
	}
	if intent := committedIntent(); intent == nil || intent.By != agentname.External {
		t.Errorf("committed pause intent = %+v; want one by the external caller", intent)
	}
	originHoldsLocalHead("tender pause: record the pause intent of " + pairSlug)
	// The record on disk is cleared and uncommitted, as a clear whose commit failed leaves it.
	writeBattenRecord(t, h, pairSlug, pausedNoIntent)
	if bare, code := verb(t, Command(), prime, "resume"); !bare.OK || code != 0 {
		t.Fatalf("resume with no slug of a batten-paused run: ok=%v error=%q", bare.OK, bare.Error)
	}
	if intent := committedIntent(); intent != nil {
		t.Errorf("committed pause intent after the resume with no slug = %+v; want it cleared", intent)
	}
	if live, _ := liveEntries(t, h); len(live) != 0 {
		t.Errorf("live entries after the resume with no slug = %+v; want the slug's entry lifted", live)
	}
	for _, tc := range []struct {
		args      []string
		wantError string
	}{
		{[]string{"--until-landed", "away"}, "--hold <reason>"},
		{[]string{"--hold", "waits", "--until-landed", "away", "--until", "90m"}, "one of --until-landed"},
		{[]string{"--hold", "waits", "--until-landed", "no-such-entry"}, "no-such-entry"},
		{[]string{"--hold", "waits", "--until", "soon"}, "RFC 3339"},
	} {
		if refused, code := verb(t, Command(), prime, append([]string{"pause", pairSlug}, tc.args...)...); refused.OK || code == 0 || !strings.Contains(refused.Error, tc.wantError) {
			t.Errorf("pause %v: ok=%v error=%q; want a refusal naming %q", tc.args, refused.OK, refused.Error, tc.wantError)
		}
	}
	if live, _ := liveEntries(t, h); len(live) != 0 {
		t.Errorf("live entries after the refused holds = %+v; want none", live)
	}
	if held, code := verb(t, Command(), prime, "pause", pairSlug, "--hold", "waits on review", "--until-landed", "away"); !held.OK || code != 0 {
		t.Fatalf("pause --hold of a run with a batten record: ok=%v error=%q", held.OK, held.Error)
	}

	// The catch-up writes a pause entry for each given run whose batten record holds an intent and has no live entry.
	// The entry of a held run carries the hold reason and what lifts the hold.
	// Its error names a run whose record does not read.
	writeBattenRecord(t, h, "unreadable", "{not json")
	writeBattenRecord(t, h, "with-intent", pausedWithIntent)
	writeBattenRecord(t, h, "without-intent", pausedNoIntent)
	writeBattenRecord(t, h, "already-paused", pausedWithIntent)
	operatorEntry := pauserecord.Entry{Scope: "already-paused", Caller: "operator", PausedAt: time.Unix(1000, 0)}
	setLiveEntries(t, h, operatorEntry)
	err = PauseIntentEntries(h.Location, []string{"unreadable", pairSlug, "with-intent", "without-intent", "already-paused", "no-record"})
	if err == nil || !strings.Contains(err.Error(), "unreadable") {
		t.Errorf("PauseIntentEntries() error = %v; want one naming the run whose record does not read", err)
	}
	intentLive, _ := liveEntries(t, h)
	byScope := map[string]pauserecord.Entry{}
	for _, entry := range intentLive {
		byScope[entry.Scope] = entry
	}
	if len(intentLive) != 3 {
		t.Errorf("live entries after PauseIntentEntries = %+v; want the two written beside the seeded one", intentLive)
	}
	if entry, ok := byScope["with-intent"]; !ok || entry.Caller != agentname.External || entry.HoldReason != "" {
		t.Errorf("entry of the run with an intent = %+v, %v; want a plain pause under the default caller", entry, ok)
	}
	if entry := byScope[pairSlug]; entry.HoldReason != "waits on review" || entry.HoldLift != (pauserecord.HoldLift{Landed: "away"}) {
		t.Errorf("entry of the held run = %+v; want one carrying the hold reason and the entry that lifts it", entry)
	}
	if entry := byScope["already-paused"]; entry.Caller != operatorEntry.Caller || !entry.PausedAt.Equal(operatorEntry.PausedAt) {
		t.Errorf("entry of the run with a live entry = %+v; want the seeded entry unchanged", entry)
	}

	// The landing of the entry the hold waits for lifts the hold and commits its intent cleared, and no other landing does.
	for _, tc := range []struct {
		landed string
		want   bool
	}{{"other", false}, {"away", true}} {
		if lifted, err := LiftLandedHold(h.Location, pairSlug, tc.landed); err != nil || lifted != tc.want {
			t.Fatalf("LiftLandedHold(%s) = %v, %v; want %v", tc.landed, lifted, err, tc.want)
		}
	}
	if intent := committedIntent(); intent != nil {
		t.Errorf("committed pause intent after the resume of the slug = %+v; want it cleared", intent)
	}
	originHoldsLocalHead("tender resume: clear the pause intent of " + pairSlug)
	if live, _ := liveEntries(t, h); len(live) != 2 {
		t.Errorf("live entries after the resume of the slug = %+v; want its entry alone lifted", live)
	}
	setLiveEntries(t, h)

	// A resume of a held slug lifts its hold and commits the intent cleared.
	if held, code := verb(t, Command(), prime, "pause", pairSlug, "--hold", "waits on review"); !held.OK || code != 0 {
		t.Fatalf("pause --hold before the resume of the slug: ok=%v error=%q", held.OK, held.Error)
	}
	if intent := committedIntent(); intent == nil {
		t.Error("committed pause intent of the held run = nil; want one for the resume to clear")
	}
	if lifted, code := verb(t, Command(), prime, "resume", pairSlug); !lifted.OK || code != 0 {
		t.Fatalf("resume of a held slug: ok=%v error=%q", lifted.OK, lifted.Error)
	}
	if intent := committedIntent(); intent != nil {
		t.Errorf("committed pause intent after the resume of the held slug = %+v; want it cleared", intent)
	}
	if live, _ := liveEntries(t, h); len(live) != 0 {
		t.Errorf("live entries after the resume of the held slug = %+v; want none", live)
	}

	// Under a standing Bolt hold, a resume of a slug with an entry of its own replaces it with a bolt-hold entry.
	// A second resume then refuses.
	// The adopt takes another subject, since a run another machine owns is refused before its hold is read.
	oslo := machinename.Identity{ID: "id-oslo", Name: "oslo"}
	adopt := boardengine.AdoptRequest{Machine: oslo.Name, Identity: oslo, Slugs: []string{"away"}, Now: time.Now().UTC()}
	if _, err := boardengine.WriteAdopt(h.BoardDir(), adopt); err != nil {
		t.Fatalf("WriteAdopt() = %v; want nil", err)
	}
	geometry, err := hubgeom.PauseGeometry(h.Location)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pauserecord.Update(geometry.RecordPath, time.Now(), func(record *pauserecord.Record) error {
		record.Live = append(record.Live, pauserecord.Entry{Scope: pairSlug, PausedAt: time.Now(), GraceEnd: time.Now(), Caller: "EXTERNAL"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	heldResume, code := verb(t, Command(), prime, "resume", pairSlug)
	if !heldResume.OK || code != 0 {
		t.Fatalf("resume under a Bolt hold: ok=%v error=%q", heldResume.OK, heldResume.Error)
	}
	if live, _ := liveEntries(t, h); len(live) != 1 || live[0].Scope != pairSlug || live[0].Caller != pauserecord.BoltHoldCaller || live[0].Machine != "oslo" {
		t.Errorf("live entries after the resume under a hold = %+v; want one bolt-hold entry of %s for oslo", live, pairSlug)
	}
	heldAgain, code := verb(t, Command(), prime, "resume", pairSlug)
	if heldAgain.OK || code == 0 || !strings.Contains(heldAgain.Error, "held by an adopt on machine oslo") {
		t.Errorf("resume of a bolt-hold slug: ok=%v error=%q; want a refusal naming machine oslo", heldAgain.OK, heldAgain.Error)
	}

	// A revive that leaves a session stopped mails the orch above the run, and says why when no orch is recorded.
	stop := tenderengine.StoppedSession{Strand: "lym:task:writer", Slug: pairSlug, Reason: "the input box holds a draft", WayOut: "clear it"}
	untold := []tenderengine.StoppedSession{stop}
	tellParents(h.Location, untold)
	if untold[0].ParentTold || untold[0].NotTold != "no orch above the run records a strand" {
		t.Errorf("stop with no orch recorded = %+v; want it not told, naming why", untold[0])
	}
	receiver := startParentOrch(t, h)
	deps := tenderengine.Deps{RecordPath: filepath.Join(t.TempDir(), "pause.json"), Pairs: []tenderengine.Pair{unlandedPair{}}, Now: time.Now}
	revived, err := reviveAndTell(h.Location, deps, pairSlug)
	if err != nil {
		t.Fatal(err)
	}
	wantReason := "shuttle: Send: the send did not land: the text stayed in the box"
	if len(revived.Stopped) != 1 || !revived.Stopped[0].ParentTold || revived.Stopped[0].NotTold != "" || revived.Stopped[0].Reason != wantReason+". The pane's last lines:\npane text" {
		t.Errorf("stopped with an orch recorded = %+v; want one, its parent told, with the whole reason", revived.Stopped)
	}
	reader, err := creelcli.NewProgramClient(h.Location, "CHECK")
	if err != nil {
		t.Fatal(err)
	}
	mails, err := reader.Log(creelengine.LogFilter{To: receiver})
	if err != nil {
		t.Fatal(err)
	}
	wantFrom := hubforge.TestShortname + ":TENDER"
	wantSubject := "[tender notice] " + pairSlug + ": a revive left lym:task:writer stopped: " + wantReason +
		"; way out: clear the text in its pane's input box, then run `lym tender revive " + pairSlug + "`; autonomy: off"
	mails = slices.DeleteFunc(mails, func(entry creelengine.LogEntry) bool { return !entry.RecordsPost() })
	if len(mails) != 1 || mails[0].From != wantFrom || mails[0].Subject != wantSubject {
		t.Errorf("mail to the orch = %+v; want one from %s with subject %q", mails, wantFrom, wantSubject)
	}

	// status lists each failed push the hub records, with the push step that clears it.
	none, code := verb(t, Command(), pairWorktree, "status")
	if !none.OK || code != 0 {
		t.Fatalf("status: ok=%v code=%d error=%q", none.OK, code, none.Error)
	}
	if rows, isArray := none.Raw["failed_pushes"].([]any); !isArray || len(rows) != 0 {
		t.Errorf("failed_pushes with no record = %v; want an empty array", none.Raw["failed_pushes"])
	}
	failure := fabriclayout.FailedPush{
		Repo:     "code",
		RepoPath: pairWorktree,
		Branch:   "feature/x",
		Class:    fabriclayout.PushFailureTransport,
		Error:    "connection refused",
	}
	if err := fabricengine.RecordPushFailure(h.Location.HubPath, failure, time.Now()); err != nil {
		t.Fatalf("RecordPushFailure: %v", err)
	}
	withRecord, code := verb(t, Command(), pairWorktree, "status")
	if !withRecord.OK || code != 0 {
		t.Fatalf("status: ok=%v code=%d error=%q", withRecord.OK, code, withRecord.Error)
	}
	rows, _ := withRecord.Raw["failed_pushes"].([]any)
	if len(rows) != 1 {
		t.Fatalf("failed_pushes = %v; want the one record", withRecord.Raw["failed_pushes"])
	}
	row, _ := rows[0].(map[string]any)
	for key, want := range map[string]any{"repo": "code", "branch": "feature/x", "class": "transport", "error": "connection refused", "count": float64(1)} {
		if row[key] != want {
			t.Errorf("failed_pushes row %s = %v; want %v", key, row[key], want)
		}
	}
	if wayForward, _ := row["way_forward"].(string); !strings.Contains(wayForward, "lym fabric push") || !strings.Contains(wayForward, pairWorktree) {
		t.Errorf("failed_pushes way_forward = %q; want the push step run in %s", wayForward, pairWorktree)
	}
}

func TestPauseAndResume_ApplyTheCallerRules(t *testing.T) {
	tiergate.Require(t, 1)
	h := newHub(t)
	prime := h.PrimeWorktree()
	agent, err := agentname.Format("lym", pairSlug, "worker")
	if err != nil {
		t.Fatal(err)
	}
	orch, err := agentname.Format("lym", "", agentname.RoleOrch)
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv(agentname.StrandNameEnv, agent)
	for _, tc := range []struct {
		name    string
		command *cobra.Command
		args    []string
	}{
		{"a hub-wide pause", Command(), []string{"pause"}},
		{"a hub-wide resume", Command(), []string{"resume"}},
		{"a pause of another slug", Command(), []string{"pause", "other-pair"}},
		{"a hub-wide revive", Command(), []string{"revive"}},
		{"a revive of another slug", Command(), []string{"revive", "other-pair"}},
		{"a reap", Command(), []string{"reap"}},
	} {
		env, code := verb(t, tc.command, prime, tc.args...)
		if env.OK || code == 0 || !strings.Contains(env.Error, "ask your parent session") {
			t.Errorf("agent %s: ok=%v error=%q; want a refusal naming the parent session", tc.name, env.OK, env.Error)
		}
	}
	if live, _ := liveEntries(t, h); len(live) != 0 {
		t.Fatalf("live entries after refusals = %+v; want none", live)
	}
	if status, code := verb(t, Command(), prime, "status"); !status.OK || code != 0 {
		t.Errorf("agent status: ok=%v error=%q; want it to succeed", status.OK, status.Error)
	}
	if revived, code := verb(t, Command(), prime, "revive", pairSlug); !revived.OK || code != 0 {
		t.Errorf("agent revive of its own pair: ok=%v error=%q; want it to succeed", revived.OK, revived.Error)
	}
	own, code := verb(t, Command(), prime, "pause", pairSlug)
	if !own.OK || code != 0 {
		t.Fatalf("agent pause of its own pair: ok=%v error=%q", own.OK, own.Error)
	}
	if live, _ := liveEntries(t, h); len(live) != 1 || live[0].Scope != pairSlug || live[0].Caller != agent {
		t.Errorf("live entries = %+v; want the pair's entry with the agent as caller", live)
	}
	if lifted, _ := verb(t, Command(), prime, "resume", pairSlug); !lifted.OK {
		t.Errorf("agent resume of its own pair: %q", lifted.Error)
	}

	const beamSlug, memberSlug = "cr-beam", "cr-member"
	hubforge.AddPairWith(t, h, beamSlug, fabricengine.AddOptions{SkipPush: true, Beam: true})
	hubforge.AddPairWith(t, h, memberSlug, fabricengine.AddOptions{SkipPush: true, Parent: beamSlug})
	beamOrch, err := agentname.Format(hubforge.TestShortname, beamSlug, agentname.RoleOrch)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(agentname.StrandNameEnv, beamOrch)
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"a hub-wide pause", []string{"pause"}, "ask your parent session"},
		{"a pause of a pair outside its beam", []string{"pause", pairSlug}, "ask your parent session"},
		{"a pause of a slug with no worktree here", []string{"pause", "cr-ghost"}, "ask your parent session"},
		{"a hub-wide revive", []string{"revive"}, "ask your parent session"},
		{"a reap", []string{"reap"}, "only the hub's orch ends orphaned processes"},
	} {
		env, code := verb(t, Command(), prime, tc.args...)
		if env.OK || code == 0 || !strings.Contains(env.Error, tc.want) {
			t.Errorf("beam orch %s: ok=%v error=%q; want a refusal holding %q", tc.name, env.OK, env.Error, tc.want)
		}
	}
	for _, slug := range []string{memberSlug, beamSlug} {
		if paused, code := verb(t, Command(), prime, "pause", slug); !paused.OK || code != 0 {
			t.Errorf("beam orch pause of %s: ok=%v error=%q; want it to succeed", slug, paused.OK, paused.Error)
		}
		if revived, code := verb(t, Command(), prime, "revive", slug); !revived.OK || code != 0 {
			t.Errorf("beam orch revive of %s: ok=%v error=%q; want it to succeed", slug, revived.OK, revived.Error)
		}
		if lifted, code := verb(t, Command(), prime, "resume", slug); !lifted.OK || code != 0 {
			t.Errorf("beam orch resume of %s: ok=%v error=%q; want it to succeed", slug, lifted.OK, lifted.Error)
		}
	}
	if live, _ := liveEntries(t, h); len(live) != 0 {
		t.Fatalf("live entries after the beam orch's resumes = %+v; want none", live)
	}

	// The prime's dobby records one piecer at work on the pair and one that handed its stop on to the orch.
	piecer, err := agentname.Format(hubforge.TestShortname, "", agentname.RolePiecer)
	if err != nil {
		t.Fatal(err)
	}
	handedOn, err := agentname.Format(hubforge.TestShortname, "", agentname.RolePiecer+"-2")
	if err != nil {
		t.Fatal(err)
	}
	unrecorded, err := agentname.Format(hubforge.TestShortname, "", agentname.RolePiecer+"-3")
	if err != nil {
		t.Fatal(err)
	}
	statePath, err := hubgeom.DobbyStatePath(h.Location, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := dobbyengine.UpdateState(statePath, func(s *dobbyengine.State) error {
		s.Piecers = []dobbyengine.PiecerState{
			// An ended piecer's unsettled entry, whose strand name the next one took.
			{Slug: memberSlug, Key: "stall-0", Strand: piecer},
			{Slug: pairSlug, Key: "stall-1", Strand: piecer},
			{Slug: pairSlug, Key: "stall-2", Strand: handedOn, OwedLine: "[dobby chase] stalled"},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		strand string
		args   []string
	}{
		{"a pause of a pair it was not started for", piecer, []string{"pause", memberSlug, "--hold", "stalled"}},
		{"a hub-wide pause", piecer, []string{"pause"}},
		{"a revive of the beam that is the run's parent", piecer, []string{"revive", beamSlug}},
		{"a pause by a piecer that handed its stop on", handedOn, []string{"pause", pairSlug}},
		{"a pause by a piecer no record names", unrecorded, []string{"pause", pairSlug}},
	} {
		t.Setenv(agentname.StrandNameEnv, tc.strand)
		env, code := verb(t, Command(), prime, tc.args...)
		if env.OK || code == 0 || !strings.Contains(env.Error, "write an escalate verdict") {
			t.Errorf("piecer %s: ok=%v error=%q; want a refusal naming the escalate verdict", tc.name, env.OK, env.Error)
		}
	}
	if live, _ := liveEntries(t, h); len(live) != 0 {
		t.Fatalf("live entries after the piecers' refusals = %+v; want none", live)
	}
	t.Setenv(agentname.StrandNameEnv, piecer)
	held, code := verb(t, Command(), prime, "pause", pairSlug, "--hold", "stalled")
	if !held.OK || code != 0 {
		t.Fatalf("piecer hold of its run: ok=%v error=%q; want it to succeed", held.OK, held.Error)
	}
	if live, _ := liveEntries(t, h); len(live) != 1 || live[0].Scope != pairSlug || live[0].Caller != piecer || live[0].HoldReason != "stalled" {
		t.Errorf("live entries = %+v; want the run's hold with the piecer as caller", live)
	}
	for _, args := range [][]string{{"revive", pairSlug}, {"resume", pairSlug}} {
		if env, code := verb(t, Command(), prime, args...); !env.OK || code != 0 {
			t.Errorf("piecer %v of its run: ok=%v error=%q; want it to succeed", args, env.OK, env.Error)
		}
	}
	if live, _ := liveEntries(t, h); len(live) != 0 {
		t.Fatalf("live entries after the piecer's resume = %+v; want none", live)
	}

	t.Setenv(agentname.StrandNameEnv, orch)
	if hubWide, _ := verb(t, Command(), prime, "pause"); !hubWide.OK {
		t.Errorf("orch hub-wide pause: %q", hubWide.Error)
	}
	if live, _ := liveEntries(t, h); len(live) != 1 || live[0].Scope != pauserecord.ScopeHub || live[0].Caller != orch {
		t.Errorf("live entries = %+v; want the hub entry with the orch as caller", live)
	}
	if reaped, code := verb(t, Command(), prime, "reap"); !reaped.OK || code != 0 {
		t.Errorf("orch reap: ok=%v error=%q; want no caller refusal", reaped.OK, reaped.Error)
	}

	// A run of the hub "own" reaches the whole test hub once "own" lists it in creel.sandbox_hubs.
	const ownerShortname = "own"
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		t.Fatal(err)
	}
	records, err := hubregistry.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	ownerBolt := fabriclayout.BoltDir(t.TempDir())
	if err := os.MkdirAll(configengine.ConfigDir(ownerBolt), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := fabricengine.WriteShortname(ownerBolt, ownerShortname); err != nil {
		t.Fatal(err)
	}
	for _, entry := range []hubregistry.Entry{
		{HubPath: filepath.Dir(ownerBolt), Shortname: ownerShortname},
		{HubPath: h.Location.HubPath, Shortname: hubforge.TestShortname},
	} {
		if err := records.Record(entry); err != nil {
			t.Fatal(err)
		}
	}
	sandboxRun, err := agentname.Format(ownerShortname, "driver-task", "worker")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(agentname.StrandNameEnv, sandboxRun)
	if unlisted, code := verb(t, Command(), prime, "resume"); unlisted.OK || code == 0 || !strings.Contains(unlisted.Error, "ask your parent session") {
		t.Errorf("run of a hub listing no sandbox, hub-wide resume: ok=%v error=%q; want a refusal naming the parent session", unlisted.OK, unlisted.Error)
	}
	sandboxes := []yamlengine.KV{{Key: creelconfig.SandboxHubsKey, Value: "[" + hubforge.TestShortname + "]"}}
	if err := configengine.Set(configengine.Dirs{Board: ownerBolt}, creelconfig.ConfigSpec(), configengine.LayerDefault, sandboxes); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"resume"}, {"pause", pairSlug}, {"resume", pairSlug}, {"revive", pairSlug}} {
		if env, code := verb(t, Command(), prime, args...); !env.OK || code != 0 {
			t.Errorf("sandbox run %v: ok=%v error=%q; want it to succeed", args, env.OK, env.Error)
		}
	}
	if live, _ := liveEntries(t, h); len(live) != 0 {
		t.Errorf("live entries after the sandbox run's resumes = %+v; want none", live)
	}
}

func TestInstallNetworkGate_TellsThePairsSlugAndInstallsNothingOutsideAHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Setenv(agentname.StrandNameEnv, "")
	t.Setenv(pauserecord.RunProcessEnv, "")
	h := newHub(t)
	allAlive := func(int, string) bool { return true }
	sentinel := pauserecord.Geometry{RecordPath: filepath.Join(t.TempDir(), "sentinel", pauserecord.RecordFileName)}
	t.Cleanup(pauserecord.InstallGate(pauserecord.Gate{Geometry: sentinel}))

	// An agent worktree nested in the prime is a git worktree whose parent is no hub.
	agentWorktrees := filepath.Join(h.PrimeWorktree(), ".claude", "worktrees")
	agentWorktree := filepath.Join(agentWorktrees, "agent")
	gitkit.Git(t, h.PrimeWorktree(), "worktree", "add", "--detach", agentWorktree)
	for _, outside := range []string{t.TempDir(), agentWorktree} {
		InstallNetworkGate(lymcwd.WithCwd(t.Context(), outside), DetachedChild{}, false)
		_, probeDone, _ := pauserecord.NetworkContext(context.Background(), "probe")
		probeDone()
	}
	pauserecord.NetworkContext(context.Background(), "left-in-flight")
	if ops, err := pauserecord.ListNetOps(sentinel.RecordPath, allAlive); err != nil || len(ops) != 1 || ops[0].Op != "left-in-flight" {
		t.Fatalf("operations under the sentinel gate = %+v, %v; want the one left in flight, since nothing was installed outside a hub", ops, err)
	}
	if _, err := os.Stat(filepath.Join(agentWorktrees, fabriclayout.BoltDirName)); !os.IsNotExist(err) {
		t.Errorf("Stat(agent worktree's sibling Bolt checkout) error = %v; want it absent", err)
	}

	InstallNetworkGate(lymcwd.WithCwd(t.Context(), h.PairCodeWorktree(pairSlug)), DetachedChild{}, false)
	_, pairProbeDone, _ := pauserecord.NetworkContext(context.Background(), "pair-probe")
	geometry, err := hubgeom.PauseGeometry(h.Location)
	if err != nil {
		t.Fatal(err)
	}
	ops, err := pauserecord.ListNetOps(geometry.RecordPath, allAlive)
	if err != nil || len(ops) != 1 || ops[0].Slug != pairSlug || ops[0].Op != "pair-probe" {
		t.Errorf("operations under the hub's record = %+v, %v; want one marked with the pair's slug", ops, err)
	}
	pairProbeDone()

	// The board's pusher starts in the hub's board worktree and is held under the empty slug, not the board's name.
	boardTests := []struct {
		name   string
		anchor string
	}{
		{"EmptySlugIsKeptNotBoard", "."},
		{"SubpathAnchoredHub", "backend"},
	}
	for _, tt := range boardTests {
		t.Run(tt.name, func(t *testing.T) {
			hub := h
			if tt.anchor != "." {
				hub = hubforge.CopyHub(t, hubforge.Shape{Anchor: tt.anchor})
			}
			boardWorktree := fabriclayout.BoardDir(hub.Location.HubPath)
			InstallNetworkGate(lymcwd.WithCwd(t.Context(), boardWorktree), DetachedChild{HubScope: true}, false)
			_, probeDone, _ := pauserecord.NetworkContext(context.Background(), "board-probe")
			t.Cleanup(probeDone)
			geometry, err := hubgeom.PauseGeometry(hub.Location)
			if err != nil {
				t.Fatal(err)
			}
			ops, err := pauserecord.ListNetOps(geometry.RecordPath, allAlive)
			if err != nil || len(ops) != 1 || ops[0].Slug != "" || ops[0].Op != "board-probe" {
				t.Errorf("operations under the hub's record = %+v, %v; want one marked with the empty slug", ops, err)
			}
		})
	}

	// The process's kind decides what the installed gate reads as covering it:
	// a run's own process is held,
	// and an operator's verb passes every live entry.
	// Each row sets the hub's live entries it reads.
	hubEntry := pauserecord.Entry{Scope: pauserecord.ScopeHub, Caller: "EXTERNAL", PausedAt: time.Now()}
	pairEntry := pauserecord.Entry{Scope: pairSlug, Caller: "EXTERNAL", PausedAt: time.Now()}
	childTests := []struct {
		name        string
		child       DetachedChild
		strand      string
		marked      bool
		runCommand  bool
		live        []pauserecord.Entry
		wantCovered bool
	}{
		{"HubScopeIgnoresTaskSlugEntry", DetachedChild{HubScope: true}, "", false, false, []pauserecord.Entry{pairEntry}, false},
		{"HubScopeHeldByHubEntry", DetachedChild{HubScope: true}, "", false, false, []pauserecord.Entry{pairEntry, hubEntry}, true},
		{"OperatorVerbPassesHubEntry", DetachedChild{}, "", false, false, []pauserecord.Entry{hubEntry}, false},
		{"OperatorVerbPassesItsPairsEntry", DetachedChild{}, "", false, false, []pauserecord.Entry{pairEntry}, false},
		{"OrchPassesHubEntry", DetachedChild{}, "ly:orch", false, false, []pauserecord.Entry{hubEntry}, false},
		{"AgentHeldByItsPairsEntry", DetachedChild{}, "ly:" + pairSlug + ":writer", false, false, []pauserecord.Entry{pairEntry}, true},
		{"UnparsableStrandHeld", DetachedChild{}, "not a strand", false, false, []pauserecord.Entry{hubEntry}, true},
		{"RunCommandHeldAndMarksItsChildren", DetachedChild{}, "", false, true, []pauserecord.Entry{hubEntry}, true},
		{"ChildOfARunCommandHeld", DetachedChild{}, "", true, false, []pauserecord.Entry{pairEntry}, true},
	}
	for _, tt := range childTests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(agentname.StrandNameEnv, tt.strand)
			mark := ""
			if tt.marked {
				mark = pauserecord.RunProcessMarked
			}
			t.Setenv(pauserecord.RunProcessEnv, mark)
			setLiveEntries(t, h, tt.live...)
			// The gate installed before the row's own reads the opposite of wantCovered,
			// so an install that does nothing fails the row.
			decoy := pauserecord.Geometry{RecordPath: filepath.Join(t.TempDir(), pauserecord.RecordFileName)}
			if _, err := pauserecord.Update(decoy.RecordPath, time.Now(), func(record *pauserecord.Record) error {
				if !tt.wantCovered {
					record.Live = []pauserecord.Entry{hubEntry}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(pauserecord.InstallGate(pauserecord.Gate{Geometry: decoy}))
			InstallNetworkGate(lymcwd.WithCwd(t.Context(), h.PairCodeWorktree(pairSlug)), tt.child, tt.runCommand)
			if got := pauserecord.GateCovered(); got != tt.wantCovered {
				t.Errorf("GateCovered() = %v; want %v", got, tt.wantCovered)
			}
			if got, want := os.Getenv(pauserecord.RunProcessEnv) != "", tt.marked || tt.runCommand; got != want {
				t.Errorf("run-process mark set = %v after InstallNetworkGate; want %v", got, want)
			}
		})
	}
}
