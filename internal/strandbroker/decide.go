// decide.go decides a broker verb: it places the caller in a scope, checks the request against it and answers the action.

package strandbroker

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/runproc"
)

// callerScope is a placed caller with the worktrees it may act in.
type callerScope struct {
	record Record
	name   agentname.Name
	orch   bool
	// own is the caller's own worktree.
	own   Worktree
	facts Facts
}

// Decide checks a request of the placed caller against the rules and answers the action the shell carries out.
// It refuses, naming the rule and a way forward, a platform that cannot place callers and a program sender.
// It refuses a caller that is neither an orchestrator nor a task strand.
// It refuses any strand, worktree or run outside the caller's scope.
// A start also refuses a role, spec or gated kind the typed request set does not admit.
// A start or relaunch is refused while tenting is off or no tenter is found.
// A git request is refused in the prime, and where it would reach past what the caller's own branch admits.
// A sandbox request is refused from a strand of the prime that is no orchestrator.
// It is refused from an orchestrator for a row no orchestrator sends, and where the sandbox judge refuses its row.
func Decide(verb string, caller Record, req Request, facts Facts) (Action, error) {
	switch verb {
	case VerbGit:
		scope, err := gitCallerScope(caller, facts)
		if err != nil {
			return Action{}, err
		}
		return scope.decideGit(req)
	case VerbSandbox:
		scope, err := sandboxCallerScope(caller, req, facts)
		if err != nil {
			return Action{}, err
		}
		return scope.decideSandbox(req)
	}
	if err := checkBrokerPeer(facts); err != nil {
		return Action{}, err
	}
	scope, err := newCallerScope(caller, facts)
	if err != nil {
		return Action{}, err
	}
	switch verb {
	case VerbStart:
		return scope.decideStart(req)
	case VerbList:
		return scope.decideList(), nil
	case VerbEnd:
		return scope.decideEnd(req)
	case VerbRelaunch:
		return scope.decideRelaunch(req)
	}
	return Action{}, refuse(RuleRequest, fmt.Sprintf("%q is no broker verb", verb), "ask for start, list, end, relaunch, git or sandbox")
}

// checkBrokerPeer refuses a platform that cannot place callers and a program sender.
func checkBrokerPeer(facts Facts) error {
	if facts.GOOS != "linux" {
		return refuse(RulePlatform, fmt.Sprintf("the broker places callers on linux only and this daemon runs on %s", facts.GOOS),
			"run the verb outside a tent, where it reaches reed in-process")
	}
	if facts.Program {
		return refuse(RuleProgram, "a program sender may not use the broker, which acts for strands only",
			"send the request from a strand's pane")
	}
	return nil
}

// newCallerScope parses the caller's name and finds its own worktree.
func newCallerScope(caller Record, facts Facts) (callerScope, error) {
	name, err := parseCallerName(caller)
	if err != nil {
		return callerScope{}, err
	}
	orch := name.Role == agentname.RoleOrch
	if !orch && name.Slug == "" {
		return callerScope{}, refuse(RuleCaller,
			fmt.Sprintf("the caller %s is neither an orchestrator nor a task strand with a slug", caller.Name),
			"ask from the orchestrator or from a strand of a task worktree")
	}
	return placeCallerScope(caller, name, orch, facts)
}

// parseCallerName parses the caller's strand name, refusing one that does not parse.
func parseCallerName(caller Record) (agentname.Name, error) {
	name, err := agentname.Parse(caller.Name)
	if err != nil {
		return agentname.Name{}, refuse(RuleCaller, fmt.Sprintf("the caller's strand name %q does not parse: %v", caller.Name, err),
			"start the strand again under a valid name")
	}
	return name, nil
}

// placeCallerScope finds the caller's own worktree, refusing a caller whose worktree the hub does not hold.
func placeCallerScope(caller Record, name agentname.Name, orch bool, facts Facts) (callerScope, error) {
	scope := callerScope{record: caller, name: name, orch: orch, facts: facts}
	own, found := scope.worktreeByPath(caller.Worktree)
	if !found {
		return callerScope{}, refuse(RuleCaller, fmt.Sprintf("the caller's worktree %s is no worktree of the hub", caller.Worktree),
			"ask from a strand of a worktree the hub holds")
	}
	scope.own = own
	return scope, nil
}

// worktreeByPath finds the worktree whose root is path.
func (s callerScope) worktreeByPath(path string) (Worktree, bool) {
	for _, worktree := range s.facts.Worktrees {
		if worktree.Path == path {
			return worktree, true
		}
	}
	return Worktree{}, false
}

// worktreeByName finds the worktree called name.
func (s callerScope) worktreeByName(name string) (Worktree, bool) {
	for _, worktree := range s.facts.Worktrees {
		if worktree.Name == name {
			return worktree, true
		}
	}
	return Worktree{}, false
}

// worktreeInScope reports whether the caller may list and act in the worktree:
// its own, and for an orchestrator every worktree it parents.
func (s callerScope) worktreeInScope(worktree Worktree) bool {
	if worktree.Path == s.own.Path {
		return true
	}
	return s.orch && s.own.Name != "" && worktree.Parent == s.own.Name
}

// actsOnRecord reports whether the caller may end or relaunch the strand:
// a task strand only a strand it started, an orchestrator any strand of a worktree in its scope.
func (s callerScope) actsOnRecord(record Record) bool {
	if !s.orch {
		return record.Starter == s.record.Name
	}
	worktree, found := s.worktreeByPath(record.Worktree)
	return found && s.worktreeInScope(worktree)
}

// listsRecord reports whether the caller may list the strand: a task strand those of its own slug.
func (s callerScope) listsRecord(record Record) bool {
	if !s.orch {
		name, err := agentname.Parse(record.Name)
		return err == nil && name.Slug == s.name.Slug
	}
	return s.actsOnRecord(record)
}

// live reports whether the record's binding names a live pane with the recorded pid.
func (s callerScope) live(record Record) bool {
	if record.PaneID == "" {
		return false
	}
	for _, pane := range s.facts.Panes {
		if pane.ID == record.PaneID && pane.PID == record.PanePID {
			return true
		}
	}
	return false
}

// strandTarget answers the record as an action's target, with its binding only when that pane is live.
func (s callerScope) strandTarget(record Record) StrandTarget {
	target := StrandTarget{GUID: record.GUID, Name: record.Name}
	if s.live(record) {
		target.PaneID, target.PanePID = record.PaneID, record.PanePID
	}
	return target
}

// recordNamed finds the strand called name among the server's records.
func (s callerScope) recordNamed(name string) (Record, error) {
	for _, record := range s.facts.Records {
		if record.Name == name {
			return record, nil
		}
	}
	return Record{}, refuse(RuleTarget, fmt.Sprintf("no strand named %q is recorded on the hub's reed server", name),
		"list the strands in scope and name one of them")
}

// ownerOf answers the process owner the runner registers under for a run in the worktree.
func ownerOf(worktree Worktree) string {
	if worktree.Slug == "" {
		return runproc.HubOwner
	}
	return worktree.Slug
}

// outOfScope refuses a subject outside the caller's scope.
func (s callerScope) outOfScope(subject string) error {
	if s.orch {
		return refuse(RuleScope, fmt.Sprintf("%s is outside the scope of %s: its own worktree and the worktrees it parents", subject, s.record.Name),
			"ask from the orchestrator of the worktree that holds it")
	}
	return refuse(RuleScope, fmt.Sprintf("%s is outside the scope of %s: its own slug's strands and the strands it started", subject, s.record.Name),
		"ask from the orchestrator of the run that holds it")
}

// requireTenting refuses a start or relaunch while tenting is off or n/a, or the host finds no tenter.
func (s callerScope) requireTenting() error {
	if !s.facts.Tenting {
		return refuse(RuleTenting,
			fmt.Sprintf("tenting is not on: %s is off or shim, or this machine's kernel cannot enforce tenter; a tented caller lives only until the switch restart reaches it", s.facts.TentingKeyName),
			"restart the session, or run the verb from a host shell")
	}
	if !s.facts.TenterFound {
		return refuse(RuleTenter, strings.TrimSpace(fmt.Sprintf("the host finds no tenter: %s", s.facts.TenterAbsence)),
			fmt.Sprintf("restart creel's daemon from a host shell once the running lym binary's path resolves, or turn %s off", s.facts.TentingKeyName))
	}
	return nil
}

// decideList answers the strands and runs in the caller's scope.
func (s callerScope) decideList() Action {
	action := Action{Verb: VerbList, Worktree: s.own, Starter: s.record.Name, Owner: ownerOf(s.own)}
	for _, record := range s.facts.Records {
		if s.listsRecord(record) {
			action.Listing.Strands = append(action.Listing.Strands, ListedStrand{
				GUID: record.GUID, Name: record.Name, Starter: record.Starter, Worktree: record.Worktree, Live: s.live(record),
			})
		}
	}
	for _, run := range s.facts.Runs {
		worktree, found := s.worktreeByName(run.Target)
		if !found || !s.worktreeInScope(worktree) {
			continue
		}
		action.Listing.Runs = append(action.Listing.Runs, ListedRun{BrokeredRun: run, EndedNoResult: !run.RunnerLive && run.Result == nil})
	}
	return action
}

// decideEnd answers an end of one strand, or of every strand of a worktree the caller parents.
func (s callerScope) decideEnd(req Request) (Action, error) {
	if req.All {
		return s.decideRunWideEnd(req)
	}
	record, err := s.recordNamed(req.Target)
	if err != nil {
		return Action{}, err
	}
	if !s.actsOnRecord(record) {
		return Action{}, s.outOfScope("the strand " + record.Name)
	}
	worktree, _ := s.worktreeByPath(record.Worktree)
	return Action{
		Verb: VerbEnd, Worktree: worktree, Starter: s.record.Name, Owner: ownerOf(worktree), Target: s.strandTarget(record),
	}, nil
}

// decideRunWideEnd answers an end of every strand of the worktree the request names.
// It serves the orchestrator that parents that worktree.
func (s callerScope) decideRunWideEnd(req Request) (Action, error) {
	target, found := s.worktreeByName(req.Target)
	if !found {
		return Action{}, refuse(RuleTarget, fmt.Sprintf("no worktree named %q is part of the hub", req.Target),
			"name a worktree the hub holds")
	}
	if !s.orch || s.own.Name == "" || target.Parent != s.own.Name {
		return Action{}, refuse(RuleRunWideEnd,
			fmt.Sprintf("%s may not end every strand of %s: only the orchestrator of the worktree that parents it may", s.record.Name, target.Name),
			"end the strands you started one at a time, or ask the parent's orchestrator")
	}
	action := Action{Verb: VerbEnd, Worktree: target, Starter: s.record.Name, Owner: ownerOf(target)}
	for _, record := range s.facts.Records {
		if record.Worktree == target.Path {
			action.Strands = append(action.Strands, s.strandTarget(record))
		}
	}
	return action, nil
}

// decideRelaunch answers a relaunch of one strand in scope, in one of the closed set of kinds.
func (s callerScope) decideRelaunch(req Request) (Action, error) {
	switch req.Relaunch {
	case RelaunchReplay, RelaunchAccount, RelaunchLoomResume:
	default:
		return Action{}, refuse(RuleRelaunchKind, fmt.Sprintf("%q is no relaunch kind", req.Relaunch),
			fmt.Sprintf("ask for %s, %s or %s", RelaunchReplay, RelaunchAccount, RelaunchLoomResume))
	}
	record, err := s.recordNamed(req.Target)
	if err != nil {
		return Action{}, err
	}
	if !s.actsOnRecord(record) {
		return Action{}, s.outOfScope("the strand " + record.Name)
	}
	if err := s.requireTenting(); err != nil {
		return Action{}, err
	}
	live := s.live(record)
	if req.Relaunch == RelaunchLoomResume {
		if !record.Driver || !live {
			return Action{}, refuse(RuleBinding,
				fmt.Sprintf("%s is not the run's driver strand bound to a live pane, which is all a loom-resume resumes", record.Name),
				"resume only the parked driver, once its pane is running")
		}
	} else if live {
		return Action{}, refuse(RuleBinding,
			fmt.Sprintf("%s is bound to a live pane, and a %s relaunches only a held or unbound strand", record.Name, req.Relaunch),
			"end the strand first, or relaunch a strand that holds no pane")
	}
	worktree, _ := s.worktreeByPath(record.Worktree)
	return Action{
		Verb: VerbRelaunch, Worktree: worktree, Starter: s.record.Name, Owner: ownerOf(worktree),
		Relaunch: req.Relaunch, Target: s.strandTarget(record),
	}, nil
}
