// reed.go defines ReedOps, the package-local seam onto reed, and builds the request that registers a run's strand.
// A hermetic fake can stand in for the seam, without a live tmux server.

package shuttleengine

import (
	"time"

	"github.com/Knatte18/loomyard/internal/reedengine"
)

// ReedOps is the subset of reed's engine API that shuttle drives.
// AddStrand and RemoveStrand register and tear down the strand a run's pane lives in.
// RemoveStrand's reason is recorded, and StrandLossCause quotes it.
// Status reports strand liveness.
// StrandLossCause says why Status lists no strand under a guid it once listed.
// SendText, SendKey, CapturePane, CapturePaneStyled and PasteSubmit are the pane-transport ops;
// PasteSubmit is one bracketed paste with an optional Enter behind it.
// PaneSize answers the width and height of the strand's pane, in cells.
// OperatorActive answers whether an attached client is active on the strand's pane within a quiet window.
// SetWaitMark sets the strand's pane wait mark, or clears it when label is empty; the mark is display only.
// EndStrandProcess, ReleaseStrandHold and RelaunchStrand are the hold ops:
// they end a strand's process while keeping its record held, end the hold, and relaunch the strand under the same GUID.
// shuttleengine depends on this interface, never on the concrete *reedengine.Engine directly.
type ReedOps interface {
	AddStrand(spec reedengine.AddSpec) (reedengine.Strand, error)
	RemoveStrand(guid string, recursive bool, reason string) (reedengine.Removed, error)
	EndStrandProcess(guid string) error
	ReleaseStrandHold(guid string) error
	RelaunchStrand(guid string, spec reedengine.RelaunchSpec) error
	Status() (reedengine.StatusResult, error)
	StrandLossCause(guid string) string
	SendText(guid, text string, submit bool) error
	SendKey(guid, key string) error
	CapturePane(guid string) (string, error)
	CapturePaneStyled(guid string) (string, error)
	PaneSize(guid string) (width, height int, err error)
	PasteSubmit(guid, text string, submit bool) error
	OperatorActive(guid string) (active bool, quiet time.Duration, err error)
	SetWaitMark(guid, label string, start time.Time) error
}

// strandAddSpec returns the request that registers the strand of a run of spec.
// The run is launched through launch on the engine engineName.
// doneWhen is the strand's done-when list, nil for a strand that must never be dropped as finished.
func strandAddSpec(spec Spec, engineName string, launch Launch, doneWhen []string) reedengine.AddSpec {
	return reedengine.AddSpec{
		Role:         spec.Role,
		NameOverride: spec.NameOverride,
		Segment:      string(spec.Segment),
		Provider:     engineName,
		CreelHooks:   launch.CreelHooks,
		Parent:       spec.Parent,
		Cmd:          launch.Cmd,
		ResumeCmd:    launch.ResumeCmd,
		SessionID:    launch.SessionID,
		Display:      spec.Display,
		DoneWhen:     doneWhen,
	}
}

// Compile-time proof that *reedengine.Engine satisfies ReedOps as-is.
var _ ReedOps = (*reedengine.Engine)(nil)
