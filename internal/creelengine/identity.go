// identity.go resolves who is calling a request from the connecting peer's process ancestry and what the client claims.

package creelengine

import (
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/agentname"
)

// maxAncestryDepth is the most processes of a peer's ancestry that are considered, the peer itself included.
const maxAncestryDepth = 256

// ErrStrandClaimOutsidePane marks a refusal of a strand claim from a process in no strand pane.
// The claim names a listed strand.
// errors.Is matches the refusal against it.
var ErrStrandClaimOutsidePane = errors.New("creel: the strand claim comes from a process in no strand pane")

// ErrProgramClaimInStrandPane marks a refusal of a program claim sent from the pane of a strand that is not an orch.
// errors.Is matches the refusal against it.
var ErrProgramClaimInStrandPane = errors.New("creel: a program claim comes from a strand pane that is no orch's")

// codedRefusal is a refusal whose text is its message and that matches a sentinel error under errors.Is.
type codedRefusal struct {
	message  string
	sentinel error
}

// Error implements error.
func (e *codedRefusal) Error() string { return e.message }

// Unwrap returns the sentinel error that the refusal matches under errors.Is.
func (e *codedRefusal) Unwrap() error { return e.sentinel }

// Claim is the identity a request states for its sender.
// The sender used may differ from it.
type Claim struct {
	// StrandName is the strand name the client's $LYM_STRAND_NAME gives.
	StrandName string `json:"strand_name,omitempty"`
	// Program is the full name of a program sender, in the form shortname:NAME.
	Program string `json:"program,omitempty"`
	// Terminal, ParentProcess and WorkingDir describe an external sender: one in no strand that claims no program.
	Terminal      string `json:"terminal,omitempty"`
	ParentProcess string `json:"parent_process,omitempty"`
	WorkingDir    string `json:"working_dir,omitempty"`
}

// resolveSender decides who sent a request.
// peerPID is the connecting process, 0 when the platform cannot tell.
// strands and strandsErr are the hub's strand listing and the error that came with it;
// parentPID reads a process's parent.
// On Linux a peer inside a live strand's pane process tree is that strand, whatever its environment says,
// and a claim never raises a pane's privilege.
// A peer in no pane that runs outside a tent for the agent in it is that agent's strand in the same way.
// doorLabel reads that agent's name off the process that was started for it.
// Elsewhere identity is the environment alone.
// A refusal of a strand claim that names a listed strand from a process in no pane wraps ErrStrandClaimOutsidePane;
// a refusal of a program claim from the pane of a strand that is not an orch wraps ErrProgramClaimInStrandPane;
// no other refusal wraps a sentinel.
func resolveSender(peerPID int, claim Claim, shortname string, strands []Strand, strandsErr error, parentPID func(int) (int, bool), doorLabel func(int) (string, bool), goos string) (Sender, error) {
	program, err := checkProgramClaim(claim, shortname)
	if err != nil {
		return Sender{}, err
	}
	if goos != "linux" {
		return resolveFromEnvironment(claim, shortname, program)
	}
	pane, unreadable := paneOfPeer(peerPID, strands, strandsErr, parentPID)
	if pane == nil {
		pane = strandBehindDoor(peerPID, strands, parentPID, doorLabel)
	}
	if pane != nil {
		if claim.StrandName != "" && claim.StrandName != pane.Name {
			return Sender{}, fmt.Errorf("creel: LYM_STRAND_NAME names %s but the calling process runs in the pane of %s", claim.StrandName, pane.Name)
		}
		if program == "" {
			return StrandSender(pane.Name), nil
		}
		if !isOrchName(pane.Name) {
			return Sender{}, &codedRefusal{
				message:  fmt.Sprintf("creel: %s may not sign as the program %s: only an orch strand's pane may claim a program name", pane.Name, program),
				sentinel: ErrProgramClaimInStrandPane,
			}
		}
		return ProgramSender(program), nil
	}
	if unreadable != "" {
		return Sender{}, fmt.Errorf("creel: the calling process is in no known strand pane and %s, so it cannot be told from a strand; nothing was done", unreadable)
	}
	if _, named := findStrand(strands, claim.StrandName); named && claim.StrandName != "" {
		return Sender{}, &codedRefusal{
			message:  fmt.Sprintf("creel: LYM_STRAND_NAME names %s but the calling process runs in no strand pane", claim.StrandName),
			sentinel: ErrStrandClaimOutsidePane,
		}
	}
	if program != "" {
		return ProgramSender(program), nil
	}
	return externalFromClaim(claim, shortname)
}

// strandBehindDoor returns the live strand whose tent asked for peerPID or for the nearest of its ancestors.
// It returns nil when there is none.
// It never returns an orch: another process of the user can forge the label, and an orch's word gives the most.
func strandBehindDoor(peerPID int, strands []Strand, parentPID func(int) (int, bool), doorLabel func(int) (string, bool)) *Strand {
	var label string
	_, found := firstAncestor(peerPID, parentPID, func(pid int) bool {
		named, ok := doorLabel(pid)
		label = named
		return ok
	})
	if !found || isOrchName(label) {
		return nil
	}
	return liveStrand(strands, label)
}

// liveStrand returns the live strand of that name, or nil when there is none.
func liveStrand(strands []Strand, name string) *Strand {
	for i := range strands {
		if strands[i].Live && strands[i].Name == name {
			return &strands[i]
		}
	}
	return nil
}

// checkProgramClaim validates a program claim:
// a well-formed upper-case name under this hub's shortname that is not EXTERNAL, the name reserved for external senders.
// It returns the empty string when the client claims none.
func checkProgramClaim(claim Claim, shortname string) (string, error) {
	if claim.Program == "" {
		return "", nil
	}
	claimed, name, err := agentname.ParseProgram(claim.Program)
	if err != nil {
		return "", fmt.Errorf("creel: refused the program claim: %w", err)
	}
	if name == agentname.External {
		return "", fmt.Errorf("creel: refused the program claim %s: %s is reserved for senders creel cannot place", claim.Program, agentname.External)
	}
	if claimed != shortname {
		return "", fmt.Errorf("creel: refused the program claim %s: this hub's shortname is %s", claim.Program, shortname)
	}
	return claim.Program, nil
}

// resolveFromEnvironment returns the sender on a platform other than Linux:
// the strand the claim names, when that name is of this hub,
// else the program claim, else the external sender.
func resolveFromEnvironment(claim Claim, shortname, program string) (Sender, error) {
	if name, err := agentname.Parse(claim.StrandName); err == nil && name.Shortname == shortname {
		return StrandSender(claim.StrandName), nil
	}
	if program != "" {
		return ProgramSender(program), nil
	}
	return externalFromClaim(claim, shortname)
}

// externalFromClaim returns the external sender of shortname that the claim's terminal, parent process and working directory describe.
func externalFromClaim(claim Claim, shortname string) (Sender, error) {
	return ExternalSender(shortname, claim.Terminal, claim.ParentProcess, claim.WorkingDir)
}

// CallerStrand returns the live strand that the process pid runs for, or nil when there is none.
// That is the one whose pane process is the nearest of pid and its ancestors.
// For a process in no pane it is the one named tentOf, whose tent asked for the process; tentOf is empty for no tent.
// The unreadable string says what keeps a process in no known pane from being told from a strand.
// It is empty when a strand is returned and when every live strand's pane process is known.
// strands and strandsErr are the hub's strand listing and the error that came with it;
// parentPID reads a process's parent.
// The strand may be an orch even on tentOf's word, which the sender of a request never is.
// So the answer guards against a mistaken call, and not against a process that forges its tent.
func CallerStrand(pid int, strands []Strand, strandsErr error, parentPID func(int) (int, bool), tentOf string) (*Strand, string) {
	pane, unreadable := paneOfPeer(pid, strands, strandsErr, parentPID)
	if pane == nil && tentOf != "" {
		pane = liveStrand(strands, tentOf)
	}
	if pane != nil {
		return pane, ""
	}
	return nil, unreadable
}

// IsOrchStrand reports whether full names an orch strand, a role that matches orch or orch-N.
func IsOrchStrand(full string) bool {
	return isOrchName(full)
}

// paneOfPeer returns the live strand whose pane process is the nearest of peerPID and its ancestors,
// or nil when there is none.
// unreadable says what keeps a peer in no known pane from being told from a strand.
// It is empty when every live strand's pane process is known.
func paneOfPeer(peerPID int, strands []Strand, strandsErr error, parentPID func(int) (int, bool)) (pane *Strand, unreadable string) {
	if strandsErr != nil {
		return nil, fmt.Sprintf("the hub's strands could not be read (%v)", strandsErr)
	}
	panes := map[int]*Strand{}
	for i := range strands {
		strand := &strands[i]
		if !strand.Live {
			continue
		}
		if strand.PanePID <= 0 {
			unreadable = fmt.Sprintf("the pane process of %s is unknown", strand.Name)
			continue
		}
		panes[strand.PanePID] = strand
	}
	if pid, found := firstAncestor(peerPID, parentPID, func(pid int) bool { return panes[pid] != nil }); found {
		return panes[pid], ""
	}
	return nil, unreadable
}

// firstAncestor returns the nearest of pid and its ancestors that matches, and whether one does within the depth limit.
func firstAncestor(pid int, parentPID func(int) (int, bool), matches func(pid int) bool) (int, bool) {
	for depth := 0; pid > 0 && depth < maxAncestryDepth; depth++ {
		if matches(pid) {
			return pid, true
		}
		parent, ok := parentPID(pid)
		if !ok || parent == pid {
			break
		}
		pid = parent
	}
	return 0, false
}
