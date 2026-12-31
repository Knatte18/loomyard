// generation.go reconciles reed.json's pane bindings with the tmux session they were minted against.
// It holds the generation stamp, its probe, and the load-time guards that clear or refuse on a mismatch.
// Pane ids restart at %0 on every tmux server rebirth, so a recorded pane id is meaningful only within one generation.

package reedengine

import (
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/Knatte18/loomyard/internal/logger"
)

// paneGenerationFormat is the tmux display-message format the generation probe reads.
// paneGenerationFieldSeparator joins its fields.
// The three fields are jointly unique across everything that can make a recorded pane id mean something different:
// session_id tells two sessions on one server apart.
// pid tells two servers on one socket apart.
// session_created tells apart a session id reused after a server rebirth.
// None of them changes over a session's life, so a healthy worktree's stamp is stable,
// and this probe never triggers a spurious clear.
const (
	paneGenerationFormat         = "#{session_id}|#{pid}|#{session_created}"
	paneGenerationFieldSeparator = "|"
	paneGenerationExpectedFields = 3
	paneGenerationSessionIDField = 0
	paneGenerationServerPIDField = 1
	paneGenerationCreatedField   = 2
)

// parsePaneGeneration turns one display-message answer into a PaneGeneration for sessionName.
//
// Never let it return a partial stamp: one would compare unequal to every later probe
// and clear this worktree's bindings on every op,
// and the refusal against a still-running orphan would never fire.
// display-message exits 0 for a -t target that names no session, and it expands the session-scoped fields to empty,
// so "|<serverpid>|" is tmux's answer for a session that is gone.
func parsePaneGeneration(sessionName, out string) (PaneGeneration, error) {
	fields := strings.Split(strings.TrimSpace(out), paneGenerationFieldSeparator)
	if len(fields) != paneGenerationExpectedFields {
		return PaneGeneration{}, fmt.Errorf("tmux answered %q for session %q; want %d %q-separated fields", out, sessionName, paneGenerationExpectedFields, paneGenerationFieldSeparator)
	}
	for _, field := range fields {
		if strings.TrimSpace(field) == "" {
			return PaneGeneration{}, fmt.Errorf("tmux answered %q for session %q; one of the %d fields is empty", out, sessionName, paneGenerationExpectedFields)
		}
	}
	return PaneGeneration{
		SessionName:   sessionName,
		TmuxSessionID: fields[paneGenerationSessionIDField],
		ServerPID:     fields[paneGenerationServerPIDField],
		Created:       fields[paneGenerationCreatedField],
	}, nil
}

// sessionNameListed reports whether sessionName is a whole line of a `list-sessions -F '#{session_name}'` answer.
// A prefix or substring match would let a sibling worktree's session stand in for the recorded one.
func sessionNameListed(listSessionsOutput, sessionName string) bool {
	for _, line := range strings.Split(listSessionsOutput, "\n") {
		if strings.TrimSpace(line) == sessionName {
			return true
		}
	}
	return false
}

// paneGenerationLocked reads sessionName's current generation off this engine's socket.
//
// Do not read a returned error as "the session is gone"; to decide that, ask list-sessions.
// On tmux 3.6, display-message exits 0 for a -t target that resolves to no session,
// and it expands the session-scoped fields to empty while the server-global #{pid} still fills:
// -t '=nosuch:' answers, for example, "|2912080|".
func (e *Engine) paneGenerationLocked(sessionName string) (PaneGeneration, error) {
	// The target stays the session's current-window form, "=<session>:", outside the strand-window seam.
	// The format reads session fields only, so whichever window is current gives the same answer.
	// A bare "=<session>" target expands every session field to empty on tmux 3.6.
	out, err := e.tmux.output("display-message", "-p", "-t", exactSessionWindowTarget(sessionName), paneGenerationFormat)
	if err != nil {
		return PaneGeneration{}, fmt.Errorf("read pane generation for session %q: %w", sessionName, err)
	}
	return parsePaneGeneration(sessionName, out)
}

// adoptPaneGenerationLocked reconciles st's recorded pane generation against the session that is
// actually live, clearing every pane binding when they disagree and re-stamping st either way.
//
// A stale binding table, such as a restored backup, a hand-copy or a reed.json older than the running session,
// names panes that exist but belong to something else,
// and a presence check in list-panes cannot tell that apart from a healthy binding.
// It can therefore report a strand live against a shell that is not running it.
//
// A probe failure never clears: it leaves st as loaded and is only logged.
// Clearing on "could not tell" would discard a healthy worktree's whole binding table over a transient tmux error,
// which is worse than the staleness this guards against.
//
// A state file with no stamp is adopted rather than cleared.
// Only a binary that predates stamps writes none,
// so such a file comes from an upgrade over a session already live, and its bindings are valid.
// Clearing them would make the first op after the upgrade tear down and relaunch every running strand.
func (e *Engine) adoptPaneGenerationLocked(st *ReedState) error {
	live, err := e.paneGenerationLocked(e.SessionName())
	if err != nil {
		e.calleeFailures.Fail("pane generation", "reed: could not read the live pane generation, leaving persisted pane bindings as they are",
			"socket", e.Socket(), "session", e.SessionName(), "err", err)
		return nil
	}
	e.calleeFailures.Recover("pane generation", "reed: live pane generation reads again", "socket", e.Socket(), "session", e.SessionName())

	recorded := st.PaneGeneration
	if !recorded.Recorded() || recorded.SameIncarnation(live) {
		// The match ignores the session name.
		// So an in-place tmux rename-session refreshes the stamp rather than reading as a different generation.
		e.stateLoadNotices.forgetGenerationClear()
		st.PaneGeneration = live
		return nil
	}

	if err := e.refuseLiveForeignSessionLocked(recorded); err != nil {
		return err
	}

	// The clear is made in memory only, so every later load of the same file clears it again;
	// only the first load of a recorded and live pair warns.
	logClear := logger.Debug
	if e.stateLoadNotices.generationClearIsNew(recorded, live) {
		logClear = logger.Warn
	}
	logClear("reed: persisted pane bindings were minted against a different tmux session incarnation, clearing them",
		"socket", e.Socket(), "session", e.SessionName(),
		"recordedSession", recorded.SessionName, "recordedTmuxSession", recorded.TmuxSessionID, "recordedServerPID", recorded.ServerPID,
		"liveTmuxSession", live.TmuxSessionID, "liveServerPID", live.ServerPID)
	e.clearAllPaneBindingsLocked(st)
	clearSelvagePaneBinding(st)
	st.PaneGeneration = live
	return nil
}

// refuseRecordedForeignSessionBeforeBootLocked returns an error for a recorded-session collision.
// The caller must hold the op lock, and call it before a boot spawns anything:
// refusing after the spawn would leave a bare session squatting on the shared per-hub server.
// It mutates nothing, and a corrupt or absent state file passes.
func (e *Engine) refuseRecordedForeignSessionBeforeBootLocked() error {
	st, err := LoadState(e.stateDir())
	if err != nil || st == nil {
		return nil
	}
	return e.refuseLiveForeignSessionLocked(st.PaneGeneration)
}

// recordedSessionVerdict is what a state file's recorded session name resolves to on this engine's socket right now.
type recordedSessionVerdict int

const (
	// recordedSessionAbsent means the recorded name is unset or is this worktree's own;
	// no session reachable on this socket has that name, so nothing can collide with it.
	recordedSessionAbsent recordedSessionVerdict = iota
	// recordedSessionLive means a session of that name is running;
	// it answered the identity probe as the same incarnation the state was recorded against.
	recordedSessionLive
	// recordedSessionUnidentifiable means reed cannot tell whether the recorded session runs on the socket:
	// the listing got no answer in time, or a session of that name is listed and did not answer the identity probe.
	recordedSessionUnidentifiable
)

// recordedSessionToProbe reports whether the recorded session name needs a look on the socket.
// An empty name and the engine's own session name need none.
func recordedSessionToProbe(recorded PaneGeneration, ownSession string) bool {
	return recorded.SessionName != "" && recorded.SessionName != ownSession
}

// recordedSessionListedOn reports whether a session listing holds the recorded name as a whole line.
// An errored listing reads as no reachable server, so nothing is listed.
func recordedSessionListedOn(listed string, listErr error, recorded PaneGeneration) bool {
	return listErr == nil && sessionNameListed(listed, recorded.SessionName)
}

// classifyProbedSession turns the identity probe's answer about a listed session into a verdict.
// A failed probe leaves the session unidentifiable.
// Another incarnation is a legitimate namesake, so it reads as absent.
func classifyProbedSession(recorded, probed PaneGeneration, probeErr error) recordedSessionVerdict {
	switch {
	case probeErr != nil:
		return recordedSessionUnidentifiable
	case !probed.SameIncarnation(recorded):
		return recordedSessionAbsent
	default:
		return recordedSessionLive
	}
}

// classifyRecordedSessionLocked resolves recorded.SessionName against this socket into a verdict.
// It returns the error alongside the verdict when the probe fails or the listing gets no answer in time,
// so the caller can quote it.
//
// Existence is answered by list-sessions, never by the generation probe's error.
// display-message exits 0 for an absent session, so a probe error means the round trip could not run.
// Reading that error as gone would fail open.
// A list-sessions that got no answer in time leaves the session unidentifiable.
// Any other errored list-sessions is read as no reachable server on this socket, so nothing runs under the recorded name.
func (e *Engine) classifyRecordedSessionLocked(recorded PaneGeneration) (recordedSessionVerdict, error) {
	if !recordedSessionToProbe(recorded, e.SessionName()) {
		return recordedSessionAbsent, nil
	}

	listed, err := e.tmux.output("list-sessions", "-F", "#{session_name}")
	if isUnanswered(err) {
		return recordedSessionUnidentifiable, err
	}
	if !recordedSessionListedOn(listed, err, recorded) {
		return recordedSessionAbsent, nil
	}

	orphan, probeErr := e.paneGenerationLocked(recorded.SessionName)
	return classifyProbedSession(recorded, orphan, probeErr), probeErr
}

// refuseLiveForeignSessionLocked refuses the operation when the recorded session is still running on this socket;
// it is not this worktree's own, or reed cannot identify it.
//
// Without the refusal, both of these are silently destructive:
//
//   - The worktree was renamed: its .lym state moves with it, but the session name follows the new basename,
//     so `resume` would boot a second session and relaunch every strand into it.
//   - A .lym directory was copied from another worktree of the same hub.
//     The socket is per hub and pane ids are server-global,
//     so the copied ids address the source worktree's live panes.
//
// A legitimate namesake is not refused:
// a new worktree that reuses the old name answers the probe with a different incarnation.
//
// Never adopt or kill the session instead: its panes may hold live agent work.
//
// A session that reed cannot identify is refused too:
// guessing that it is gone would launch a second copy of every strand or target another worktree's panes.
//
// A transient probe failure must not give two checks of one recorded value different verdicts,
// or a boot can leave a bare session on the shared per-hub server.
func (e *Engine) refuseLiveForeignSessionLocked(recorded PaneGeneration) error {
	verdict, probeErr := e.classifyRecordedSessionLocked(recorded)
	switch verdict {
	case recordedSessionAbsent:
		return nil
	case recordedSessionUnidentifiable:
		if isUnanswered(probeErr) {
			return fmt.Errorf(
				"this worktree's reed state was recorded against tmux session %q, and the server on socket %q gave no answer in time, so reed cannot tell whether that session runs (%w) — "+
					"run this command again once the tmux server answers",
				recorded.SessionName, e.Socket(), probeErr)
		}
		return fmt.Errorf(
			"this worktree's reed state was recorded against tmux session %q, which IS listed on socket %q but did not answer reed's identity probe (%w) — "+
				"reed will not guess whether it is the session this state was recorded against, because continuing on a wrong guess would launch a second copy of every strand. "+
				"Re-run this command; if it is refused again, %s",
			recorded.SessionName, e.Socket(), probeErr, e.foreignSessionWayOut(recorded))
	}

	return fmt.Errorf(
		"this worktree's reed state was recorded against tmux session %q, which is STILL RUNNING on socket %q and is not this worktree's session (%q) — "+
			"either the worktree directory was renamed while its session was up, or a .lym directory was copied here from another worktree. "+
			"Continuing would launch a second copy of every strand and leave %q running unreachably. "+
			"To go on, %s",
		recorded.SessionName, e.Socket(), e.SessionName(), recorded.SessionName, e.foreignSessionWayOut(recorded))
}

// foreignSessionWayOut returns the steps out of a refusal over the recorded session, worded to follow a comma.
func (e *Engine) foreignSessionWayOut(recorded PaneGeneration) string {
	return fmt.Sprintf(
		"run \"lym reed down\", which ends this worktree's own session, drops its reed state with the strands recorded there "+
			"and leaves %q running, then re-run this command. "+
			"%q may be another worktree's own session; ending it, only when no worktree needs it and after attaching to it to rescue its work, "+
			"is the operator's step: \"%s -L %s kill-session -t '=%s'\"",
		recorded.SessionName, recorded.SessionName, e.TmuxPath(), e.Socket(), recorded.SessionName)
}

// stateLoadNotices remembers the last pane-binding clear a state load logged at Warn.
// A state load clears in memory and never saves;
// so the next load of the same file clears again and would log the same line.
// The first clear of a pair or set warns, a repeat of it logs at Debug,
// and a load that finds nothing to clear forgets the record.
// It is safe for concurrent use.
type stateLoadNotices struct {
	mu sync.Mutex

	generationLogged bool
	generationPair   [2]PaneGeneration

	conflictLogged bool
	conflictSet    string
}

// generationClearIsNew reports whether the clear of this recorded and live pair differs from the last one logged.
// It records this pair as the last one logged.
func (n *stateLoadNotices) generationClearIsNew(recorded, live PaneGeneration) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	pair := [2]PaneGeneration{recorded, live}
	isNew := !n.generationLogged || n.generationPair != pair
	n.generationLogged = true
	n.generationPair = pair
	return isNew
}

// forgetGenerationClear drops the recorded generation pair, so a later mismatch warns again.
func (n *stateLoadNotices) forgetGenerationClear() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.generationLogged = false
}

// conflictClearIsNew reports whether the cleared strand GUIDs differ from the last set logged.
// It records this set as the last one logged.
func (n *stateLoadNotices) conflictClearIsNew(cleared []string) bool {
	set := strings.Join(slices.Sorted(slices.Values(cleared)), ",")
	n.mu.Lock()
	defer n.mu.Unlock()
	isNew := !n.conflictLogged || n.conflictSet != set
	n.conflictLogged = true
	n.conflictSet = set
	return isNew
}

// forgetConflictClear drops the recorded cleared set, so a later conflict warns again.
func (n *stateLoadNotices) forgetConflictClear() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.conflictLogged = false
}
