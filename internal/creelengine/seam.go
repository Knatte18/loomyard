// seam.go declares the Delivery interface that reaches a hub's strand panes, and the Sender type of a resolved caller.

package creelengine

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
)

// Strand is one strand of the hub, identified by its full name and GUID.
type Strand struct {
	// Name is the strand's full agent name.
	Name string
	// GUID is the strand's identity for its whole life.
	GUID string
	// Worktree is the absolute path of the worktree that holds the strand.
	Worktree string
	// Slug is the task slug of the worktree, empty in the prime.
	Slug string
	// Live reports whether the strand has a running pane.
	// A dormant strand keeps its mail and queue.
	Live bool
	// PanePID is the process id of the strand's pane process, 0 when unknown.
	PanePID int
	// CreelHooks reports whether the strand's session was launched with creel's hooks, so creel can ring the strand.
	CreelHooks bool
}

// Delivery reaches the panes of a hub's strands.
// Its methods list strands, read whether they are idle or paused, and type into or interrupt their panes.
type Delivery interface {
	// Strands lists every strand of the hub.
	Strands() ([]Strand, error)
	// Idle reports whether the strand's agent is idle and may be typed into.
	// A not-idle answer names its reason in Stall when the operator can act on it, and leaves Stall empty otherwise.
	Idle(strand Strand) (Idleness, error)
	// Paused reports whether a pause covers the strand.
	Paused(strand Strand) (bool, error)
	// ClaimPause records the strand in the live pause entry that covers it.
	// An uncovered strand records nothing, and the claim's Covered is false.
	ClaimPause(strand Strand) (PauseClaim, error)
	// Send types one line into the strand's pane and confirms it landed.
	// Callers check for ErrBusy and ErrNotLanded.
	Send(strand Strand, text string) error
	// Command runs one command of the closed set in the strand's session and confirms it landed.
	// Callers check for ErrBusy and ErrNotLanded.
	Command(strand Strand, command Command) error
	// Interrupt sends the guarded interrupt to the strand's running turn.
	// It clears the prompt that the interrupt restores.
	// Callers check for ErrNoRunningTurn and ErrTurnNotShown, and for ErrClearFailed with `errors.Is`.
	Interrupt(strand Strand) error
}

// PauseClaim is the answer to a claim that a live pause entry covers a strand.
type PauseClaim struct {
	// Covered reports whether a live pause entry covered the strand and now owns it.
	Covered bool
	// StillLive reports whether the entry that owns the strand is still live, read again at each call.
	// It is nil when the claim is uncovered.
	StillLive func() (bool, error)
}

// Idleness reports whether a strand's agent may be typed into, and why not when it may not.
type Idleness struct {
	// Idle reports whether the strand's agent may be typed into.
	Idle bool
	// Stall names why a not-idle strand cannot take typed input.
	// It is empty on an idle answer, and on any not-idle reading that names no reason,
	// such as a running turn or an active operator.
	Stall Stall
	// NoTurn reports whether no turn is in progress whatever the strand's input box holds,
	// so a draft leaves it true while Idle is false.
	NoTurn bool
	// TurnEndedAt is when the hook-derived reading that decided NoTurn began.
	// It is zero when the pane decided or a turn is in progress.
	TurnEndedAt time.Time
}

// Stall is the reason a delivery to a live strand waits on something the operator can act on.
type Stall string

const (
	// StallTooShort means the strand's pane is too short to show the input box.
	StallTooShort Stall = "too-short"
	// StallDraft means the strand's input box holds a draft.
	StallDraft Stall = "draft"
	// StallNoInputBox means the strand's pane shows no input box.
	StallNoInputBox Stall = "no-input-box"
)

// Reason renders the stall for a reader, with the way forward where there is one.
// An unknown stall renders as its own text.
func (s Stall) Reason() string {
	switch s {
	case StallTooShort:
		return "the pane is too short to show the input box; way forward: give the strand's pane more rows, as `lym reed attach` from a taller terminal does"
	case StallDraft:
		return "the input box holds a draft; the delivery waits until it is sent or cleared"
	case StallNoInputBox:
		return "the pane shows no input box: it runs no agent, or a dialog covers the box, and the delivery waits until the box shows"
	default:
		return string(s)
	}
}

var (
	// ErrBusy means the pane guard held a send, or a text that did not land was cleared from the input box again.
	// Nothing typed is left in the pane, and the caller retries later.
	ErrBusy = errors.New("creel: the receiver is busy, and nothing typed is left in its pane")
	// ErrNotLanded means a send was typed but its landing was not confirmed, so it must never be typed again.
	ErrNotLanded = errors.New("creel: the text was typed but not confirmed")
	// ErrNoRunningTurn means an interrupt found no running turn and sent nothing.
	ErrNoRunningTurn = errors.New("creel: the receiver has no running turn")
	// ErrTurnNotShown means an interrupt sent nothing:
	// the pane shows no turn though the session's state says one runs.
	// The turn may still be running.
	ErrTurnNotShown = errors.New("creel: the session's state says a turn runs, but the receiver's pane shows none, so no interrupt key was sent and the turn may go on; the pane's text is in lym's log; way forward: interrupt it again, or press Esc in its pane")
	// ErrClearFailed means the interrupt was sent and only the clear of the prompt it restored failed.
	ErrClearFailed = errors.New("creel: the interrupt was sent, but clearing the prompt it restored failed")
)

// SenderKind tells the three kinds of caller apart.
type SenderKind int

const (
	// KindStrand is an agent in a strand of the hub.
	KindStrand SenderKind = iota
	// KindProgram is a Go program naming itself with an upper-case name.
	KindProgram
	// KindExternal is a caller creel cannot place: a terminal, or a session outside any strand.
	KindExternal
)

// Sender is a resolved caller.
type Sender struct {
	// Name is the full agent name: a strand's, a program's, or "<shortname>:EXTERNAL".
	Name string
	Kind SenderKind
	// Terminal, ParentProcess and WorkingDir are the envelope creel sees of an EXTERNAL sender.
	Terminal      string
	ParentProcess string
	WorkingDir    string
}

// StrandSender returns the sender for the strand with the given full name.
func StrandSender(name string) Sender { return Sender{Name: name, Kind: KindStrand} }

// ProgramSender returns the sender for the program with the given full name, such as "ly:BATTEN".
func ProgramSender(name string) Sender { return Sender{Name: name, Kind: KindProgram} }

// ExternalSender returns the EXTERNAL sender of a hub with the envelope creel saw.
// The shortname must be a valid one.
func ExternalSender(shortname, terminal, parentProcess, workingDir string) (Sender, error) {
	name, err := agentname.FormatProgram(shortname, agentname.External)
	if err != nil {
		return Sender{}, fmt.Errorf("creel: cannot name the EXTERNAL sender: %w", err)
	}
	return Sender{
		Name: name, Kind: KindExternal,
		Terminal: terminal, ParentProcess: parentProcess, WorkingDir: workingDir,
	}, nil
}

// Envelope renders what creel saw of an EXTERNAL sender as "parent, terminal, directory", leaving out what is empty.
func (s Sender) Envelope() string {
	if s.Kind != KindExternal {
		return ""
	}
	var parts []string
	for _, part := range []string{s.ParentProcess, s.Terminal, s.WorkingDir} {
		if part != "" {
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, ", ")
}

// isOrchName reports whether full names an orch strand, a role that matches orch or orch-N.
func isOrchName(full string) bool {
	name, err := agentname.Parse(full)
	return err == nil && agentname.MatchesRole(name.Role, agentname.RoleOrch)
}

// privileged reports whether the sender may inject, interrupt and hold on another strand:
// EXTERNAL, a program and an orch strand.
func (s Sender) privileged() bool {
	return s.Kind != KindStrand || isOrchName(s.Name)
}
