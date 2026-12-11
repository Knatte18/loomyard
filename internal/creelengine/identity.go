// identity.go resolves who is calling a request from the connecting peer's process ancestry and what the client claims.
// It also checks the pane of a tented peer against the strand identity records.

package creelengine

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
)

// maxAncestryDepth bounds the walk up a peer's parents, so a cyclic or absurdly deep ancestry ends the walk.
const maxAncestryDepth = 256

// ErrStrandClaimOutsidePane marks a refusal of a strand claim from a process in no strand pane.
// The claim names a listed strand.
// errors.Is matches the refusal against it.
// The Go client returns it for that refusal, with the daemon's message as its text.
var ErrStrandClaimOutsidePane = errors.New("creel: the strand claim comes from a process in no strand pane")

// ErrProgramClaimInStrandPane marks a refusal of a program claim sent from the pane of a strand that is not an orch.
// errors.Is matches the refusal against it.
// The Go client returns it for that refusal, with the daemon's message as its text.
var ErrProgramClaimInStrandPane = errors.New("creel: a program claim comes from a strand pane that is no orch's")

// codedRefusal is a refusal whose text is its message and that matches a sentinel error under errors.Is.
type codedRefusal struct {
	message  string
	sentinel error
}

func (e *codedRefusal) Error() string { return e.message }

func (e *codedRefusal) Unwrap() error { return e.sentinel }

// Claim is what a client sends with each request.
// It states who the client says it is;
// the daemon decides who it is from the peer's process ancestry where the platform allows.
type Claim struct {
	// StrandName is the client's $LYM_STRAND_NAME.
	StrandName string `json:"strand_name,omitempty"`
	// Program is the full name of a program sender, set only through the Go client API; the CLI has no flag for it.
	Program string `json:"program,omitempty"`
	// Terminal, ParentProcess and WorkingDir are the envelope an EXTERNAL sender is shown with.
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
// Elsewhere identity is the environment alone.
// A refusal of a strand claim that names a listed strand from a process in no pane wraps ErrStrandClaimOutsidePane;
// a refusal of a program claim from the pane of a strand that is not an orch wraps ErrProgramClaimInStrandPane;
// no other refusal wraps a sentinel.
func resolveSender(peerPID int, claim Claim, shortname string, strands []Strand, strandsErr error, parentPID func(int) (int, bool), goos string) (Sender, error) {
	program, err := checkProgramClaim(claim, shortname)
	if err != nil {
		return Sender{}, err
	}
	if goos != "linux" {
		return resolveFromEnvironment(claim, shortname, program)
	}
	pane, unreadable := paneOfPeer(peerPID, strands, strandsErr, parentPID)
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

// checkProgramClaim validates a program claim:
// a well-formed upper-case name under this hub's shortname that is not EXTERNAL.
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

// resolveFromEnvironment decides identity off Linux:
// the strand name when it names a strand of this hub, else the program claim, else EXTERNAL.
func resolveFromEnvironment(claim Claim, shortname, program string) (Sender, error) {
	if name, err := agentname.Parse(claim.StrandName); err == nil && name.Shortname == shortname {
		return StrandSender(claim.StrandName), nil
	}
	if program != "" {
		return ProgramSender(program), nil
	}
	return externalFromClaim(claim, shortname)
}

func externalFromClaim(claim Claim, shortname string) (Sender, error) {
	return ExternalSender(shortname, claim.Terminal, claim.ParentProcess, claim.WorkingDir)
}

// PaneOf answers which live strand's pane the process pid sits in, walking its ancestry, the process itself first.
// The unreadable string says what keeps a process in no known pane from being told from a strand.
// It is empty when every live strand's pane process is known.
// strands and strandsErr are the hub's strand listing and the error that came with it;
// parentPID reads a process's parent.
func PaneOf(pid int, strands []Strand, strandsErr error, parentPID func(int) (int, bool)) (*Strand, string) {
	return paneOfPeer(pid, strands, strandsErr, parentPID)
}

// IsOrchStrand reports whether full names an orch strand, a role that matches orch or orch-N.
func IsOrchStrand(full string) bool {
	return isOrchName(full)
}

// paneOfPeer walks the peer's ancestry, the peer itself first, and returns the live strand whose pane process it meets.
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

// firstAncestor walks pid's ancestry, pid itself first, and answers the first process that matches.
// The walk ends at a process whose parent cannot be read, one that is its own parent, or maxAncestryDepth.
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

// PlacedPane is a live pane of the hub's reed server and the strand whose identity record binds it.
type PlacedPane struct {
	// PID is the pid of the pane's process.
	PID int
	// Strand is the full name of the strand the record names.
	Strand string
}

// checkTentedPlacement refuses a peer whose pane reed's state places otherwise than the strand identity records.
// A tented session can rewrite reed's state to take another strand's name or to leave its own pane unnamed.
// The records lie where no tent writes.
// strands are the hub's strands by reed's state, and placed the panes the records bind.
// parentPID reads a process's parent.
// The peer passes when a record that binds its pane names the strand reed's state gives that pane.
// It also passes when neither places it in any pane.
func checkTentedPlacement(peerPID int, strands []Strand, placed []PlacedPane, parentPID func(int) (int, bool)) error {
	recorded := map[int][]string{}
	for _, pane := range placed {
		recorded[pane.PID] = append(recorded[pane.PID], pane.Strand)
	}
	var names []string
	if pid, found := firstAncestor(peerPID, parentPID, func(pid int) bool { return len(recorded[pid]) > 0 }); found {
		names = recorded[pid]
	}
	stated := ""
	if pane, _ := paneOfPeer(peerPID, strands, nil, parentPID); pane != nil {
		stated = pane.Name
	}
	switch {
	case stated == "" && len(names) == 0, slices.Contains(names, stated):
		return nil
	case len(names) == 0:
		return fmt.Errorf("creel: the calling process sits in the pane reed's state gives %s, and no strand identity record binds that pane, so it cannot be told from another strand; nothing was done; way forward: remove %s and add it anew, since only the add writes its record",
			stated, stated)
	case stated == "":
		return fmt.Errorf("creel: the calling process sits in the pane of %s by the strand identity records, but reed's state lists no strand in that pane; nothing was done",
			strings.Join(names, " and "))
	default:
		return fmt.Errorf("creel: the calling process sits in the pane of %s by the strand identity records, but reed's state gives that pane to %s; nothing was done",
			strings.Join(names, " and "), stated)
	}
}
