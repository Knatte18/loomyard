// facts.go declares the values the broker's rules read and the Action they answer with.

package strandbroker

import (
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/sandboxhub"
)

// Record is a strand's identity as the broker reads it from the identity records of the daemon's own server.
type Record struct {
	GUID string
	// Name is the strand's full agent name.
	Name string
	// Worktree is the path of the worktree the strand belongs to, which a Worktree's Path names.
	Worktree string
	// Starter is the full name of the strand that started this one.
	Starter string
	// Socket is the path of the reed server the record's binding is on.
	Socket string
	// PaneID and PanePID are the record's pane binding, zero without one.
	PaneID  string
	PanePID int
	// Driver reports whether the record's name is a run's driver strand.
	Driver bool
}

// Pane is one live pane of reed's server: its id and the pid of its process.
type Pane struct {
	ID  string
	PID int
}

// Worktree is one worktree of the hub.
type Worktree struct {
	Name string
	// Path is the pair's worktree root, against which a run's output files resolve.
	Path string
	// Slug is empty in the prime.
	Slug string
	// Parent is the name of the worktree the run's origin record names as its parent.
	Parent string
	// Beam reports whether the worktree is a beam, whose slug owns its processes.
	Beam bool
}

// BrokeredRun is one run the broker started, as the shell reads it from the run directory and the process records.
type BrokeredRun struct {
	ID          string     `json:"id"`
	Kind        GatedKind  `json:"kind,omitempty"`
	Target      string     `json:"target"`
	Attempt     int        `json:"attempt,omitempty"`
	OutputFiles []string   `json:"outputFiles,omitempty"`
	Starter     string     `json:"starter,omitempty"`
	RunnerLive  bool       `json:"runnerLive"`
	Result      *RunResult `json:"result,omitempty"`
	// Strand is the strand an ungated run started, zero until its startup passed.
	Strand RunStrand `json:"strand"`
	// Envelope is the stop envelope a loom-arbiter run judges.
	Envelope string `json:"envelope,omitempty"`
	// Step and Paths are a fabric-merge run's, and Batch a webster-reset run's.
	Step  string   `json:"step,omitempty"`
	Paths []string `json:"paths,omitempty"`
	Batch int      `json:"batch,omitempty"`
}

// Facts is everything the rules read besides the request and the caller.
type Facts struct {
	GOOS string
	// Program reports whether the request carries a program claim.
	Program bool
	// Tenting reports whether tenting is on for the hub: its switch on, on a kernel that enforces tenter.
	Tenting bool
	// TenterFound reports whether the host runner finds a tenter.
	TenterFound bool
	// TenterAbsence is the text that says why none was found.
	TenterAbsence string
	// TentingKeyName is the full name of the config key that turns tenting on and off.
	TentingKeyName string
	// ProviderEngines are the engines whose launch is an LLM provider session.
	ProviderEngines []string
	// Socket is the path of the daemon's own reed server, whose records and panes these facts hold.
	Socket string
	// Panes are the live panes of the daemon's own reed server.
	Panes []Pane
	// Records are the identity records of the daemon's own server.
	Records   []Record
	Worktrees []Worktree
	Runs      []BrokeredRun
	// Git is what was read of the caller's own worktree, filled for a git request alone.
	Git fabricengine.HostGitFacts
	// Sandbox is what was read on the host for a sandbox request alone: the caller's sandbox list and the target hub.
	Sandbox sandboxhub.Facts
}

// StrandTarget is a strand an Action acts on, with the pane its record binds when that pane is live on the server.
// The pane is empty for a held or unbound strand, so nothing is killed for it.
type StrandTarget struct {
	GUID    string
	Name    string
	PaneID  string
	PanePID int
}

// ListedStrand is a strand a list answers, with whether its record's pane is live.
type ListedStrand struct {
	GUID    string `json:"guid"`
	Name    string `json:"name"`
	Starter string `json:"starter,omitempty"`
	// Worktree is the path of the strand's worktree.
	Worktree string `json:"worktree"`
	Live     bool   `json:"live"`
	// RunDir is the shuttle run directory of the strand's last run, empty when no run names it.
	RunDir string `json:"runDir,omitempty"`
}

// ListedRun is a brokered run a list answers.
type ListedRun struct {
	BrokeredRun
	// EndedNoResult marks a run whose runner is gone with no result recorded.
	EndedNoResult bool `json:"endedNoResult,omitempty"`
}

// Listing is what a list answers.
type Listing struct {
	Strands []ListedStrand `json:"strands,omitempty"`
	Runs    []ListedRun    `json:"runs,omitempty"`
}

// Action is what the shell carries out for an admitted request.
type Action struct {
	Verb string
	// Worktree is the worktree the action acts in.
	Worktree Worktree
	// Starter is the full name of the caller, which reed records as the starter of strands the runner adds.
	Starter string
	// Owner is the process owner the runner registers under: the target's slug, or the hub's own owner in the prime.
	Owner    string
	Spec     *Spec
	Prompt   string
	Gated    GatedKind
	Attempt  int
	Step     string
	Paths    []string
	Batch    int
	Envelope string
	Report   string
	Relaunch RelaunchKind
	// Target is the strand an end or a relaunch acts on.
	Target StrandTarget
	// Join is the run id of a live run a gated start joins, in place of starting one.
	Join string
	// Strands are the strands of a run-wide end.
	Strands []StrandTarget
	Listing Listing
	// Git is the operation of an admitted git request.
	Git *GitRequest
	// Sandbox is the admitted row of a sandbox request, with the child's argv the judge built.
	Sandbox *sandboxhub.Admission
}
