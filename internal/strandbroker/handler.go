// handler.go is the broker's shell.
// It serves creel's broker verbs by placing the caller, deciding, and carrying out the action.

package strandbroker

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/creelengine"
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
func (h *Handler) Serve(verb string, peer creelengine.BrokerPeer, request json.RawMessage) (json.RawMessage, error) {
	brokerVerb, err := brokerVerbOf(verb)
	if err != nil {
		return nil, err
	}
	var req Request
	if err := json.Unmarshal(request, &req); err != nil {
		return nil, refuse(RuleRequest, fmt.Sprintf("the request does not decode: %v", err), "send a JSON body of the shape the verb takes")
	}
	facts, err := h.facts()
	if err != nil {
		return nil, err
	}
	facts.GOOS = peer.GOOS
	facts.Program = peer.Program != ""
	caller, err := h.placeCaller(peer, facts)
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
	action, err := Decide(brokerVerb, caller, req, facts)
	if err != nil {
		return nil, err
	}
	answer, err := h.carryOut(action)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(answer)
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
	}
	return "", refuse(RuleRequest, fmt.Sprintf("%q is no broker verb", verb), "ask for start, list, end or relaunch")
}

// placeCaller finds the strand whose pane holds the peer, from the peer's ancestry and the gathered facts.
// A platform that cannot place callers and a program sender are left to Decide, which refuses them with their own rule.
func (h *Handler) placeCaller(peer creelengine.BrokerPeer, facts Facts) (Record, error) {
	if facts.GOOS != "linux" || facts.Program {
		return Record{}, nil
	}
	return Place(h.ancestryOf(peer.PID), facts.Panes, facts.Records, facts.Socket)
}

// ancestryOf lists pid and its parents, pid first, up to the first process with no readable parent.
func (h *Handler) ancestryOf(pid int) []int {
	seen := map[int]bool{}
	var ancestry []int
	for pid > 0 && !seen[pid] {
		seen[pid] = true
		ancestry = append(ancestry, pid)
		parent, ok := h.deps.ParentPID(pid)
		if !ok {
			break
		}
		pid = parent
	}
	return ancestry
}

// carryOut runs the effects of an admitted action and answers what the verb answers.
func (h *Handler) carryOut(action Action) (Answer, error) {
	switch action.Verb {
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

// primeLocation resolves the location of the hub's prime worktree.
func (h *Handler) primeLocation() (*lymcwd.Location, error) {
	return lymcwd.NamedWorktree(h.deps.HubPath, strings.TrimSuffix(filepath.Base(h.deps.HubPath), fabriclayout.HubSuffix))
}
