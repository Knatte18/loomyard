// client.go is the tented half of the broker: a Client turns shuttle's Broker calls into broker requests over creel.

package strandbroker

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// Client implements shuttleengine.Broker over a creel client, and sends the git and sandbox requests.
// Each call builds one Request and sends it as a broker verb of the creel daemon.
// The daemon places the caller from its peer and identity record alone.
type Client struct {
	creel *creelengine.Client
	// retryCap bounds how long a call retries while no daemon, or only an older one, answers.
	// It bounds each exchange with a daemon too.
	retryCap time.Duration
}

var _ shuttleengine.Broker = (*Client)(nil)

// NewClient returns a Client that sends its requests through creel.
// It retries an unreachable broker for at most retryCap, and waits at most retryCap for each answer.
func NewClient(creel *creelengine.Client, retryCap time.Duration) *Client {
	return &Client{creel: creel, retryCap: retryCap}
}

// Start asks the broker to start an ungated run of spec, with the spec's prompt as the request's text.
// Every field of spec that Spec declares travels, the ones the broker refuses included,
// so the broker refuses it with its rule.
func (c *Client) Start(spec shuttleengine.Spec) (shuttleengine.BrokerTicket, error) {
	wire := specOf(spec)
	answer, err := c.call(creelengine.VerbBrokerStart, Request{Spec: &wire, Prompt: spec.Prompt})
	return ticketOf(answer), err
}

// StartKind asks the broker to start the gated kind for target, with attempt the arbiter attempt of a loom-step.
func (c *Client) StartKind(kind, target string, attempt int) (shuttleengine.BrokerTicket, error) {
	answer, err := c.call(creelengine.VerbBrokerStart, Request{Gated: GatedKind(kind), Target: target, Attempt: attempt})
	return ticketOf(answer), err
}

// StartKindWith asks the broker to start the gated kind for target with the arguments args carries.
func (c *Client) StartKindWith(kind, target string, args shuttleengine.GatedArgs) (shuttleengine.BrokerTicket, error) {
	request := Request{Gated: GatedKind(kind), Target: target, Step: args.Step, Paths: args.Paths, Batch: args.Batch}
	answer, err := c.call(creelengine.VerbBrokerStart, request)
	return ticketOf(answer), err
}

// StartArbiter asks the broker to start the loom-arbiter kind for target over the stop the two files record.
func (c *Client) StartArbiter(target, envelopePath, reportPath string) (shuttleengine.BrokerTicket, error) {
	answer, err := c.call(creelengine.VerbBrokerStart, Request{Gated: KindLoomArbiter, Target: target, Envelope: envelopePath, Report: reportPath})
	return ticketOf(answer), err
}

// Relaunch asks the broker to relaunch the strand target in the named kind.
func (c *Client) Relaunch(kind, target string) (shuttleengine.BrokerTicket, error) {
	answer, err := c.call(creelengine.VerbBrokerRelaunch, Request{Relaunch: RelaunchKind(kind), Target: target})
	return ticketOf(answer), err
}

// End asks the broker to end the strand with the given full name.
func (c *Client) End(strand string) error {
	_, err := c.call(creelengine.VerbBrokerEnd, Request{Target: strand})
	return err
}

// List asks the broker for the strands and runs in the caller's scope.
// A run whose runner is gone with no result recorded reads as ended, never judged from its runner's liveness here.
// A recorded gate verdict of pass or fail becomes the run's gate outcome, and an empty one reads as no gate.
func (c *Client) List() (shuttleengine.BrokerListing, error) {
	answer, err := c.call(creelengine.VerbBrokerList, Request{})
	if err != nil {
		return shuttleengine.BrokerListing{}, err
	}
	var listing shuttleengine.BrokerListing
	for _, strand := range answer.Strands {
		listing.Strands = append(listing.Strands, shuttleengine.BrokeredStrand{
			Name: strand.Name, GUID: strand.GUID, Starter: strand.Starter, RunDir: strand.RunDir, Live: strand.Live,
		})
	}
	for _, run := range answer.Runs {
		listing.Runs = append(listing.Runs, shuttleengine.BrokeredRun{
			ID: run.ID, Kind: string(run.Kind), OutputFiles: run.OutputFiles,
			StrandGUID: run.Strand.GUID, StrandName: run.Strand.Name,
			Ended: run.EndedNoResult, Result: resultOf(run.Result),
		})
	}
	return listing, nil
}

// Git asks the broker to run one git operation in the caller's own worktree and answers what git answered.
// A git command that fails answers its exit status with a nil error; an error is a refusal or an unreachable broker.
func (c *Client) Git(req GitRequest) (GitAnswer, error) {
	answer, err := c.call(creelengine.VerbBrokerGit, Request{Git: &req})
	if err != nil {
		return GitAnswer{}, err
	}
	if answer.Git == nil {
		return GitAnswer{}, fmt.Errorf("strand broker: the answer to %s holds no git result", creelengine.VerbBrokerGit)
	}
	return *answer.Git, nil
}

// Sandbox asks the broker to run one row of the sandbox verb table and answers the row's exit status and outputs.
// A row whose child fails answers its exit status with a nil error; an error is a refusal or an unreachable broker.
func (c *Client) Sandbox(req SandboxRequest) (SandboxAnswer, error) {
	answer, err := c.call(creelengine.VerbBrokerSandbox, Request{Sandbox: &req})
	if err != nil {
		return SandboxAnswer{}, err
	}
	if answer.Sandbox == nil {
		return SandboxAnswer{}, fmt.Errorf("strand broker: the answer to %s holds no sandbox result", creelengine.VerbBrokerSandbox)
	}
	return *answer.Sandbox, nil
}

// call sends request as the broker verb and decodes the answer.
// A refusal or an unreachable broker returns creel's own error, whose text carries the way forward.
func (c *Client) call(verb string, request Request) (Answer, error) {
	body, err := json.Marshal(request)
	if err != nil {
		return Answer{}, fmt.Errorf("strand broker: encode the %s request: %w", verb, err)
	}
	raw, err := c.creel.Broker(verb, body, c.retryCap)
	if err != nil {
		return Answer{}, err
	}
	var answer Answer
	if err := json.Unmarshal(raw, &answer); err != nil {
		return Answer{}, fmt.Errorf("strand broker: decode the answer to %s: %w", verb, err)
	}
	return answer, nil
}

// ticketOf maps the answer of a start or relaunch onto the ticket a join finds the run by.
func ticketOf(answer Answer) shuttleengine.BrokerTicket {
	return shuttleengine.BrokerTicket{RunID: answer.RunID, RunDir: answer.ShuttleRunDir}
}

// resultOf maps a recorded result onto shuttle's, and answers nil for a run with none.
func resultOf(result *RunResult) *shuttleengine.BrokeredResult {
	if result == nil {
		return nil
	}
	mapped := &shuttleengine.BrokeredResult{
		Outcome: shuttleengine.Outcome(result.Outcome), Answer: result.Answer, RunDir: result.ShuttleRunDir, Error: result.Error,
		SessionID: result.SessionID, LastAssistantMessage: result.LastAssistantMessage,
		APIError: result.APIError, DeathCause: result.DeathCause,
		StartError: result.StartError, SetupScreen: result.SetupScreen,
	}
	switch result.GateVerdict {
	case GateVerdictPass:
		mapped.Gate = &shuttleengine.GateOutcome{Passed: true}
	case GateVerdictFail:
		mapped.Gate = &shuttleengine.GateOutcome{Passed: false}
	}
	return mapped
}

// specOf copies every field of spec that Spec declares, the fields the broker refuses included.
// A field no request carries, a gate or a hold deferral, stays behind.
func specOf(spec shuttleengine.Spec) Spec {
	requires := make([]json.RawMessage, 0, len(spec.Requires))
	for _, requirement := range spec.Requires {
		encoded, err := json.Marshal(string(requirement))
		if err != nil {
			panic(fmt.Sprintf("strand broker: a string failed to encode: %v", err))
		}
		requires = append(requires, encoded)
	}
	if len(requires) == 0 {
		requires = nil
	}
	return Spec{
		Role:                   spec.Role,
		Round:                  spec.Round,
		RowName:                spec.RowName,
		Segment:                string(spec.Segment),
		ConfigRole:             string(spec.ConfigRole),
		Engine:                 spec.Engine,
		Model:                  spec.Model,
		Effort:                 spec.Effort,
		Version:                spec.Version,
		PermissionMode:         spec.PermissionMode,
		OutputFiles:            spec.OutputFiles,
		PromptEngine:           spec.PromptEngine,
		HandWrittenPrompt:      spec.HandWrittenPrompt,
		Skills:                 spec.Skills,
		SkipSkillLoadTurn:      spec.SkipSkillLoadTurn,
		SkillLoadTimeout:       spec.SkillLoadTimeout,
		Advisor:                spec.Advisor,
		ContextCap:             spec.ContextCap,
		Interactive:            spec.Interactive,
		QuietHold:              spec.QuietHold,
		APIErrorRetries:        spec.APIErrorRetries,
		Timeout:                spec.Timeout,
		DeadlineLead:           spec.DeadlineNotice.Lead,
		DeadlineLimitKey:       spec.DeadlineNotice.LimitKey,
		Unawaited:              spec.Unawaited,
		EndsWithSession:        spec.EndsWithSession,
		NoCarryOver:            spec.NoCarryOver,
		ForkSubagents:          spec.ForkSubagents,
		KeepPane:               spec.KeepPane,
		TranscriptCopied:       spec.TranscriptCopied,
		DenyPublish:            spec.DenyPublish,
		ReadOnly:               spec.ReadOnly,
		DisplayAnchor:          string(spec.Display.Anchor),
		NameOverride:           spec.NameOverride,
		Parent:                 spec.Parent,
		ResumeSessionID:        spec.ResumeSessionID,
		ResumeRunDir:           spec.ResumeRunDir,
		ContextAfterCompaction: spec.ContextAfterCompaction,
		TurnHookCommand:        spec.TurnHookCommand,
		RemoteControlName:      spec.RemoteControlName,
		AllowRawTmux:           spec.AllowRawTmux,
		OutsideTenter:          spec.OutsideTenter,
		AwaitedShellPrefixes:   spec.AwaitedShellPrefixes,
		Requires:               requires,
	}
}
