// strandpane.go checks that a strand's pane can take keys, and holds the errors that say why it cannot.

package shuttleengine

import (
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/reedengine"
)

// inputSleep is the time seam for tests to control pacing.
var inputSleep = time.Sleep

const (
	agentPaneProbeAttempts = 3
	agentPaneProbeInterval = 250 * time.Millisecond
)

// ErrPaneNotReady marks the refusal for a strand whose captured pane shows no input-ready provider.
// A caller matches it with errors.Is instead of matching message text; a failed capture does not wrap it.
var ErrPaneNotReady = errors.New("shuttle: the strand's pane shows no input-ready provider")

// requireReadyAgentPane fails unless guid's strand has a live pane.
// It also fails unless a capture of that pane classifies as StartupReady.
// It tells a provider that failed at launch apart from one still booting.
// A shell prompt styled with the provider's ready marker may false-pass; this is a known residual limitation.
func requireReadyAgentPane(reed ReedOps, engine Engine, guid string) error {
	if err := requireLiveStrand(reed, guid); err != nil {
		return err
	}

	var lastCaptureErr error
	for attempt := 0; attempt < agentPaneProbeAttempts; attempt++ {
		if attempt > 0 {
			inputSleep(agentPaneProbeInterval)
		}
		capture, err := reed.CapturePane(guid)
		if err != nil {
			// A capture error may be transient noise;
			// only after every attempt fails does it become the reported reason.
			lastCaptureErr = err
			continue
		}
		lastCaptureErr = nil
		if engine.Startup(capture) == StartupReady {
			return nil
		}
	}
	if lastCaptureErr != nil {
		return fmt.Errorf("shuttle: capture strand %q's pane to confirm the provider TUI: %w", guid, lastCaptureErr)
	}
	return paneNotReadyError{msg: fmt.Sprintf("shuttle: strand %q's pane shows no input-ready provider TUI — either the provider is still starting up (retry once it is ready), or its process exited (launch failure or crash) while the pane's shell stayed alive, in which case keys would be executed by the shell instead of reaching an agent", guid)}
}

// paneNotReadyError carries the full not-ready message while it satisfies errors.Is(err, ErrPaneNotReady).
// The message is kept exactly as operators and tests know it.
type paneNotReadyError struct{ msg string }

func (e paneNotReadyError) Error() string { return e.msg }
func (e paneNotReadyError) Unwrap() error { return ErrPaneNotReady }

// ErrStrandGone reports that a strand can take no keys.
// Reed does not track it, holds no pane id for it, or its pane is dead.
// A caller matches it with errors.Is to tell a lost strand from every other failure of a run.
var ErrStrandGone = errors.New("shuttle: the strand can take no keys")

// strandGoneError carries the liveness lookup's full message while it satisfies errors.Is(err, ErrStrandGone).
// The message is kept exactly as operators and tests know it.
type strandGoneError struct{ msg string }

func (e strandGoneError) Error() string { return e.msg }
func (e strandGoneError) Unwrap() error { return ErrStrandGone }

// requireLiveStrand fails unless guid's strand is tracked by reed and bound to a live pane.
// This guards against tmux send-keys exiting 0 on dead panes.
func requireLiveStrand(reed ReedOps, guid string) error {
	_, err := liveStrand(reed, guid)
	return err
}

// liveStrand returns guid's strand as reed reports it.
// It fails unless the strand is tracked and bound to a live pane;
// an untracked strand, a cleared pane binding and a dead pane fail with an error wrapping ErrStrandGone.
func liveStrand(reed ReedOps, guid string) (reedengine.StrandStatus, error) {
	status, err := reed.Status()
	if err != nil {
		return reedengine.StrandStatus{}, fmt.Errorf("shuttle: check strand liveness: %w", err)
	}
	for _, s := range status.Strands {
		if s.GUID != guid {
			continue
		}
		if !s.Live {
			// Reed reports a strand as not live both when its pane died and when it holds no pane id for it.
			// Only the first is a run that ended.
			// For the second, naming a terminal outcome or a dead pane is wrong:
			// the agent may still be working in a pane tmux reports alive, so the error names the dropped binding.
			if s.PaneID == "" {
				return reedengine.StrandStatus{}, strandGoneError{msg: fmt.Sprintf("shuttle: reed tracks strand %q but holds no pane id for it — either its pane binding was cleared as stale (reed does that when the persisted pane generation is not the session incarnation now running: a restored backup, a copied .lym, or a reed.json older than the session) or the strand was added anchor:hidden and never given a pane. Its agent may still be working in a pane reed can no longer address, so keys have nowhere to go; check \"lym reed status\"", guid)}
			}
			return reedengine.StrandStatus{}, strandGoneError{msg: fmt.Sprintf("shuttle: strand %q has no live pane — its run already reached a terminal outcome or its pane died; keys would be silently dropped", guid)}
		}
		return s, nil
	}
	// The same branch is reached by a completed run, and also by several causes with the run still unfinished:
	// a `lym reed remove`, a `down`/`up` cycle, or a server rebirth.
	// So the message states what was observed, then lists the causes.
	return reedengine.StrandStatus{}, strandGoneError{msg: fmt.Sprintf("shuttle: strand %q is not tracked by reed — either its run completed and was cleaned up, or reed's strand table was reset under it (a reed remove/down, or a lost or rebuilt reed.json); check \"lym reed status\"", guid)}
}
