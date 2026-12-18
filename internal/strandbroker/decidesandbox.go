// decidesandbox.go decides a sandbox request: who may send one, and the sandbox judge's verdict on its row.

package strandbroker

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/sandboxhub"
)

// sandboxCallerScope places the caller of a sandbox request.
// It admits a task strand outside the prime.
// It admits an orchestrator, numbered or not, unless the request names a row an orchestrator does not send.
// It refuses a platform that cannot place callers and a program sender first.
func sandboxCallerScope(caller Record, req Request, facts Facts) (callerScope, error) {
	if err := checkBrokerPeer(facts); err != nil {
		return callerScope{}, err
	}
	name, err := parseCallerName(caller)
	if err != nil {
		return callerScope{}, err
	}
	orch := agentname.MatchesRole(name.Role, agentname.RoleOrch)
	if orch && req.Sandbox != nil && !sandboxhub.OrchMaySend(req.Sandbox.Row) {
		return callerScope{}, refuse(RuleCaller,
			fmt.Sprintf("%s is an orchestrator, which drives a sandbox hub its own hub lists with %s alone",
				caller.Name, strings.Join(sandboxhub.OrchRows(), ", ")),
			"send that row, send the request from a strand of a task worktree, or run the verb from a host shell")
	}
	scope, err := placeCallerScope(caller, name, orch, facts)
	if err != nil {
		return callerScope{}, err
	}
	if !orch && scope.own.Slug == "" {
		return callerScope{}, refuse(RuleCaller,
			fmt.Sprintf("%s is no task strand, and only a task strand or an orchestrator drives a sandbox hub its own hub lists", caller.Name),
			"send the request from a strand of a task worktree, or run the verb from a host shell")
	}
	return scope, nil
}

// decideSandbox judges the row a sandbox request names, for the placed caller, on the host facts read for it.
// The judge's refusal becomes the broker's, keeping its detail and way forward.
func (s callerScope) decideSandbox(req Request) (Action, error) {
	if req.Sandbox == nil {
		return Action{}, refuse(RuleRequest, "the sandbox request carries no row",
			"send the target's shortname, the row's verb path and its positionals in the request's sandbox field")
	}
	admission, err := sandboxhub.Judge(s.record.Name, req.Sandbox.hubRequest(), s.facts.Sandbox)
	if err != nil {
		return Action{}, sandboxRefusal(err)
	}
	return Action{Verb: VerbSandbox, Worktree: s.own, Starter: s.record.Name, Owner: ownerOf(s.own), Sandbox: &admission}, nil
}

// judgeWayForward separates the way forward that ends each refusal of the sandbox judge from its detail.
const judgeWayForward = "; way forward: "

// sandboxRefusal turns a refusal of the sandbox judge into the broker's, split at its last way forward.
func sandboxRefusal(err error) *Refusal {
	text := err.Error()
	cut := strings.LastIndex(text, judgeWayForward)
	if cut < 0 {
		return refuse(RuleSandbox, text, "pick a row and a form that `lym sandbox --help` lists")
	}
	return refuse(RuleSandbox, text[:cut], text[cut+len(judgeWayForward):])
}

// SandboxRequestOf carries req, a request of the sandbox verb table, as the broker's sandbox request.
func SandboxRequestOf(req sandboxhub.Request) SandboxRequest {
	wire := SandboxRequest{Target: req.Target, Row: req.Row, Slug: req.Slug, Payload: req.Payload}
	for _, flag := range req.Flags {
		wire.Flags = append(wire.Flags, SandboxFlag{Name: flag.Name, Value: flag.Value})
	}
	return wire
}

// hubRequest answers the request of the sandbox verb table r carries.
func (r SandboxRequest) hubRequest() sandboxhub.Request {
	req := sandboxhub.Request{Target: r.Target, Row: r.Row, Slug: r.Slug, Payload: r.Payload}
	for _, flag := range r.Flags {
		req.Flags = append(req.Flags, sandboxhub.FlagValue{Name: flag.Name, Value: flag.Value})
	}
	return req
}
