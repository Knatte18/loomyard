// handler.go is the broker's shell.
// It serves creel's broker verbs by placing the caller, deciding, and carrying out the action.

package strandbroker

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

var _ creelengine.Broker = (*Handler)(nil)

// Deps are the seams a Handler reaches the hub through.
type Deps struct {
	// HubPath is the path of the hub whose daemon mounts the handler.
	HubPath string
	// Wire builds the reed engine and the shuttle runner of the worktree at location, from its own configs.
	Wire func(location *lymcwd.Location) (*reedengine.Engine, *shuttleengine.Runner, error)
	// ParentPID answers the parent of a process, and false when it has none or cannot be read.
	ParentPID func(pid int) (int, bool)
}

// Handler serves the broker's verbs for one hub's daemon.
// It is safe for concurrent use: it keeps nothing between calls.
type Handler struct {
	deps Deps
}

// New returns a Handler over deps.
func New(deps Deps) *Handler {
	return &Handler{deps: deps}
}

// Serve answers one broker verb of the peer.
// It places the caller from the peer's process tree and the identity records of the hub's reed server alone.
// It decides the request against the caller's scope and carries out the admitted action.
// An error is a refusal that names its rule and a way forward, or the failure of an effect.
func (h *Handler) Serve(verb string, peer creelengine.BrokerPeer, request json.RawMessage) (encoded json.RawMessage, err error) {
	brokerVerb, err := brokerVerbOf(verb)
	if err != nil {
		return nil, err
	}
	var req Request
	var caller Record
	var answer Answer
	if brokerVerb == VerbGit {
		defer func() { logGitServed(caller, req.Git, answer.Git, err) }()
	}
	if err := json.Unmarshal(request, &req); err != nil {
		return nil, refuse(RuleRequest, fmt.Sprintf("the request does not decode: %v", err), "send a JSON body of the shape the verb takes")
	}
	facts, err := h.facts()
	if err != nil {
		return nil, err
	}
	facts.GOOS = peer.GOOS
	facts.Program = peer.Program != ""
	caller, err = h.placeCaller(peer, facts)
	if err != nil {
		return nil, err
	}
	gone, err := peer.Gone()
	if err != nil {
		return nil, fmt.Errorf("strand broker: poll the connecting process: %w", err)
	}
	if gone {
		return nil, refuse(RulePlacement, "the connecting process exited before the broker placed it", "send the request again from the strand's pane")
	}
	var host *fabricengine.HostGit
	var location *lymcwd.Location
	if brokerVerb == VerbGit {
		// Decide runs both checks again; running them first keeps a refused caller or request from any host read.
		if _, err := gitCallerScope(caller, facts); err != nil {
			return nil, err
		}
		if err := checkGitRequest(req); err != nil {
			return nil, err
		}
		host, location, err = h.gitFacts(caller, &facts, req)
		if err != nil {
			return nil, err
		}
		defer func() {
			if host == nil {
				return
			}
			if err := host.Close(); err != nil {
				logger.Warn("strand broker: a git operation's private directory could not be removed", "error", err)
			}
		}()
	}
	action, err := Decide(brokerVerb, caller, req, facts)
	if err != nil {
		return nil, err
	}
	answer, err = h.carryOut(action, host, location, facts)
	if err != nil {
		return nil, err
	}
	encoded, err = json.Marshal(answer)
	if err != nil {
		return nil, fmt.Errorf("strand broker: encode the answer: %w", err)
	}
	return encoded, nil
}

// brokerVerbOf maps one of creel's broker verbs onto the verb Decide takes.
func brokerVerbOf(verb string) (string, error) {
	switch verb {
	case creelengine.VerbBrokerStart:
		return VerbStart, nil
	case creelengine.VerbBrokerList:
		return VerbList, nil
	case creelengine.VerbBrokerEnd:
		return VerbEnd, nil
	case creelengine.VerbBrokerRelaunch:
		return VerbRelaunch, nil
	case creelengine.VerbBrokerGit:
		return VerbGit, nil
	}
	return "", refuse(RuleRequest, fmt.Sprintf("%q is no broker verb", verb), "ask for start, list, end, relaunch or git")
}

// gitFacts opens the host git of the caller's own worktree, or of its records worktree for a records commit or pull.
// It fills facts.Git with what judging req takes.
// A board commit or pull reads its facts of the hub's Bolt checkout and opens no host git, so its HostGit is nil.
// The caller's worktree is one of the facts' worktrees, and req holds a well-formed git body.
// The caller of gitFacts closes a returned HostGit; on an error nothing is left open.
func (h *Handler) gitFacts(caller Record, facts *Facts, req Request) (*fabricengine.HostGit, *lymcwd.Location, error) {
	own := slices.IndexFunc(facts.Worktrees, func(worktree Worktree) bool { return worktree.Path == caller.Worktree })
	location, err := lymcwd.NamedWorktree(h.deps.HubPath, facts.Worktrees[own].Name)
	if err != nil {
		return nil, nil, err
	}
	op := hostGitOpOf(req.Git)
	if op.Kind.OnBolt() {
		facts.Git, err = fabricengine.ReadHostBoltFacts(h.deps.HubPath, op)
		if err != nil {
			return nil, nil, err
		}
		return nil, location, nil
	}
	open, read := fabricengine.OpenHostGit, fabricengine.ReadHostGitFacts
	if op.Kind == fabricengine.HostGitRecordsCommit || op.Kind == fabricengine.HostGitRecordsPull {
		open, read = fabricengine.OpenHostRecordsGit, fabricengine.ReadHostRecordsFacts
	}
	host, err := open(location)
	if err != nil {
		return nil, nil, err
	}
	facts.Git, err = read(host, location, op)
	if err != nil {
		return nil, nil, errors.Join(err, host.Close())
	}
	return host, location, nil
}

// hostGitOpOf maps the git body of a request onto the operation the host runs.
func hostGitOpOf(req *GitRequest) fabricengine.HostGitOp {
	return fabricengine.HostGitOp{
		Kind:       fabricengine.HostGitOpKind(req.Op),
		Pathspecs:  req.Pathspecs,
		All:        req.All,
		Update:     req.Update,
		Message:    req.Message,
		AllowEmpty: req.AllowEmpty,
		Mode:       fabricengine.ResetMode(req.Mode),
		Target:     req.Target,
	}
}

// logGitServed records one git verb served, refused or run, with its caller, operation and outcome.
// The outcome is the exit status of a run operation, the rule of a broker refusal, or the text of any other failure.
// It logs at Warn because the daemon's log threshold drops every Info line.
func logGitServed(caller Record, req *GitRequest, answer *GitAnswer, err error) {
	var operation string
	if req != nil {
		operation = req.Op
	}
	var outcome any
	var refusal *Refusal
	switch {
	case errors.As(err, &refusal):
		outcome = refusal.Rule
	case err != nil:
		outcome = err
	default:
		outcome = answer.ExitCode
	}
	logger.Warn("strand broker: served a git operation", "caller", caller.Name, "operation", operation, "outcome", outcome)
}

// placeCaller finds the strand whose pane holds the peer, from the peer's ancestry and the gathered facts.
// A platform that cannot place callers and a program sender are left to Decide, which refuses them with their own rule.
func (h *Handler) placeCaller(peer creelengine.BrokerPeer, facts Facts) (Record, error) {
	if facts.GOOS != "linux" || facts.Program {
		return Record{}, nil
	}
	return Place(ancestryOf(peer.PID, h.deps.ParentPID), facts.Panes, facts.Records, facts.Socket)
}

// carryOut runs the effects of an admitted action and answers what the verb answers.
// host, location and facts are read for a git action alone.
func (h *Handler) carryOut(action Action, host *fabricengine.HostGit, location *lymcwd.Location, facts Facts) (Answer, error) {
	switch action.Verb {
	case VerbGit:
		return h.runGit(action, host, location, facts), nil
	case VerbList:
		return h.list(action)
	case VerbEnd:
		if err := h.end(action); err != nil {
			return Answer{}, err
		}
		return Answer{Ended: endedNames(action)}, nil
	case VerbStart:
		if action.Join != "" {
			return h.joinAnswer(action)
		}
		return h.spawnRunner(action, action.Prompt)
	}
	return h.spawnRunner(action, "")
}

// runGit runs the admitted git operation over the facts it was admitted on and answers as git would.
// A board commit or pull runs in the hub's Bolt checkout.
func (h *Handler) runGit(action Action, host *fabricengine.HostGit, location *lymcwd.Location, facts Facts) Answer {
	op := hostGitOpOf(action.Git)
	var result fabricengine.HostGitResult
	if op.Kind.OnBolt() {
		result = fabricengine.RunHostBoltOperation(h.deps.HubPath, op)
	} else {
		result = fabricengine.RunHostGitOperation(host, location, op, facts.Git)
	}
	return Answer{Git: &GitAnswer{
		ExitCode: result.ExitCode, Stdout: result.Stdout, Stderr: result.Stderr, Commit: result.Commit,
		Skip: string(result.Skip), SkipDetail: result.SkipDetail,
	}}
}

// joinAnswer answers the run a gated start joins, and starts nothing.
func (h *Handler) joinAnswer(action Action) (Answer, error) {
	root, err := h.shuttleRunRoot(action.Worktree)
	if err != nil {
		return Answer{}, err
	}
	return Answer{RunID: action.Join, ShuttleRunDir: root}, nil
}

// list answers the action's listing, each strand with the run directory of its last run.
func (h *Handler) list(action Action) (Answer, error) {
	listing := action.Listing
	for i, strand := range listing.Strands {
		runDir, err := h.runDirOf(strand)
		if err != nil {
			logger.Warn("strand broker: a strand's run directory could not be found, so its listing leaves it empty",
				"strand", strand.Name, "error", err)
			continue
		}
		listing.Strands[i].RunDir = runDir
	}
	return Answer{Listing: listing}, nil
}

// runDirOf finds the shuttle run directory of the strand, empty when no run names it.
func (h *Handler) runDirOf(strand ListedStrand) (string, error) {
	location, err := lymcwd.NamedWorktree(h.deps.HubPath, filepath.Base(strand.Worktree))
	if err != nil {
		return "", err
	}
	cfg, err := h.shuttleConfig(location)
	if err != nil {
		return "", err
	}
	_, runDir, err := shuttleengine.FindRun(cfg, location.AnchorPath(), strand.GUID)
	if err != nil {
		if errors.Is(err, shuttleengine.ErrNoRunRecord) {
			return "", nil
		}
		return "", fmt.Errorf("strand broker: find the run of strand %s: %w", strand.Name, err)
	}
	return runDir, nil
}

// primeLocation resolves the location of the prime worktree of the hub at hubPath.
func primeLocation(hubPath string) (*lymcwd.Location, error) {
	return lymcwd.NamedWorktree(hubPath, strings.TrimSuffix(filepath.Base(hubPath), fabriclayout.HubSuffix))
}
