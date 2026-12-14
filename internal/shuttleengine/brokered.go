// brokered.go is the run loop's tented half: a runner built over a Broker starts, joins and stops runs through it.
// A tented process reaches no reed socket, so a host runner the broker spawns holds each run and records its result.
// This file reads that listing.
// It also holds BrokerReed, the ReedOps that answers from the listing and refuses every pane operation.
// And it holds StartWithResult, the host runner's start, which reports how a failed one ended.

package shuttleengine

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/reedengine"
)

// Broker is the runner's view of the strand broker, in shuttle's own vocabulary.
// The broker spawns a detached host runner for each started run, and a started run is held there, never in the caller.
type Broker interface {
	// Start asks the broker to start an ungated run of spec, whose Prompt travels as text.
	Start(spec Spec) (BrokerTicket, error)
	// StartKind asks the broker to start the named gated kind for target; attempt is the arbiter attempt of a loom-step.
	StartKind(kind, target string, attempt int) (BrokerTicket, error)
	// StartKindWith asks the broker to start the named gated kind for target with the arguments args carries.
	StartKindWith(kind, target string, args GatedArgs) (BrokerTicket, error)
	// StartArbiter asks the broker to start the loom-arbiter kind for target over one stop.
	// envelopePath is the stop envelope and reportPath the driver's report, empty when there is none.
	StartArbiter(target, envelopePath, reportPath string) (BrokerTicket, error)
	// Relaunch asks the broker to relaunch the named kind for target.
	Relaunch(kind, target string) (BrokerTicket, error)
	// End asks the broker to end the strand with the given full name.
	End(strand string) error
	// List answers the strands and runs inside the caller's scope.
	List() (BrokerListing, error)
}

// GatedArgs carries what a gated start needs beyond its kind and target.
// A kind reads only its own fields, and the others stay zero.
type GatedArgs struct {
	// Step is the step of a merge the kind runs.
	Step string
	// Paths are the paths a stage step stages.
	Paths []string
	// Batch is the batch a reset returns to.
	Batch int
}

// BrokerTicket is the broker's immediate answer to a start or relaunch.
type BrokerTicket struct {
	// RunID is the id of the brokered run, which a join finds the run by.
	RunID string
	// RunDir is the shuttle run directory the host runner writes under the target worktree.
	RunDir string
}

// BrokerListing is one reading of the strands and runs inside the caller's scope.
type BrokerListing struct {
	Strands []BrokeredStrand
	Runs    []BrokeredRun
}

// BrokeredStrand is one strand the broker lists for the caller.
type BrokeredStrand struct {
	// Name is the strand's full name, which End takes.
	Name string
	GUID string
	// Starter names what started the strand.
	Starter string
	// RunDir is the shuttle run directory of the strand's run, empty when it has none.
	RunDir string
	Live   bool
}

// BrokeredRun is one run the broker lists for the caller.
type BrokeredRun struct {
	ID   string
	Kind string
	// OutputFiles are the run's output files as absolute paths, empty for a gated kind that names none.
	OutputFiles []string
	// StrandGUID and StrandName identify the strand the host runner started for an ungated run once its startup passed.
	// Both are empty until then.
	StrandGUID string
	StrandName string
	// Ended reports a run whose host runner is gone with no result recorded.
	Ended bool
	// Result is the run's recorded result, nil while the run is running.
	Result *BrokeredResult
}

// BrokeredResult is the result a host runner records when its run ends.
type BrokeredResult struct {
	Outcome Outcome
	// Gate is the gate's verdict, nil when the run had no gate.
	Gate *GateOutcome
	// Answer is the kind's own answer as raw JSON, empty for an ungated run.
	Answer json.RawMessage
	// RunDir is the shuttle run directory of the run.
	RunDir string
	// Error is the failure text of a run that could not finish, with its way forward; empty on a recorded outcome.
	Error string
	// SessionID, LastAssistantMessage, APIError and DeathCause are those of an ungated run's Result.
	SessionID            string
	LastAssistantMessage string
	APIError             string
	DeathCause           string
	// StartError is the text of the error of a provider that never became ready, empty for a run that started.
	StartError string
	// SetupScreen marks a StartError whose start ended on the provider's setup or login screen.
	SetupScreen bool
}

// ErrNoBrokerRequest marks an operation of a brokered runner that no broker request covers.
var ErrNoBrokerRequest = errors.New("shuttle: no broker request covers this operation")

// ErrJoinCapPassed marks a join that gave up on its cap while the run was still held by its host runner.
// The run keeps running; a later join by its id reads its result.
var ErrJoinCapPassed = errors.New("shuttle: the join cap passed before the run recorded its result")

// ErrStrandNotListed marks a stop of a strand the broker's listing does not hold:
// the strand is gone, or it lies outside the caller's scope.
var ErrStrandNotListed = errors.New("shuttle: the broker lists no such strand")

// IgnoreStrandNotListed returns err, or nil when err wraps ErrStrandNotListed.
// It serves the reclaim of a strand that may already be gone.
// The caller's scope must hold every strand the reclaim could still find.
func IgnoreStrandNotListed(err error) error {
	if errors.Is(err, ErrStrandNotListed) {
		return nil
	}
	return err
}

// NoBrokerRequest returns the refusal of what, an operation inside a tent that no broker request covers.
// The error wraps ErrNoBrokerRequest and names running the verb from a host shell, outside the tent, as the way forward.
func NoBrokerRequest(what string) error {
	return fmt.Errorf("%w: %s; run the verb from a host shell, outside the tent", ErrNoBrokerRequest, what)
}

// brokeredHandle is the part of a Run that a brokered run holds in place of a run loop: the broker's id of the run.
type brokeredHandle struct {
	id string
}

// NewBrokeredRunner returns a Runner that starts, joins and stops runs through broker instead of driving reed itself.
// Its reed is a BrokerReed over broker, so every pane operation refuses.
// A join gives up after joinCap with an error wrapping ErrJoinCapPassed; a non-positive joinCap never gives up.
// Every other constructor leaves the broker unset, which keeps the in-process runner.
func NewBrokeredRunner(broker Broker, engines EngineSet, anchorPath, worktreeRoot string, cfg Config, joinCap time.Duration) *Runner {
	runner := NewRunner(NewBrokerReed(broker), engines, anchorPath, worktreeRoot, cfg)
	runner.broker = broker
	runner.joinCap = joinCap
	return runner
}

// StartWithResult is Start for a caller that records how a failed start ended:
// beside the error it returns the Result the startup teardown classified, with its outcome and run directory.
// The Result is zero when the start succeeds or fails before a run exists.
func (r *Runner) StartWithResult(spec Spec) (*Run, Result, error) {
	return r.start(spec, GateSpec{})
}

// Brokered reports whether the runner reaches its runs through a broker.
func (r *Runner) Brokered() bool {
	return r.broker != nil
}

// requireBroker returns the runner's told-path error, or an error when it holds no broker.
// what names the caller's method.
func (r *Runner) requireBroker(what string) error {
	if r.toldErr != nil {
		return r.toldErr
	}
	if r.broker == nil {
		return fmt.Errorf("shuttle: %s needs a runner built with NewBrokeredRunner; use the in-process path outside a tent", what)
	}
	return nil
}

// RunKind starts the named gated kind for target through the broker and joins it until its result is recorded.
// attempt is the arbiter attempt of a loom-step.
// The answer carries the recorded gate verdict and the kind's own answer, whatever the gate's verdict was.
func (r *Runner) RunKind(kind, target string, attempt int) (BrokeredResult, error) {
	if err := r.requireBroker("RunKind"); err != nil {
		return BrokeredResult{}, err
	}
	ticket, err := r.broker.StartKind(kind, target, attempt)
	if err != nil {
		return BrokeredResult{}, err
	}
	return r.joinResult(ticket.RunID)
}

// RunKindWith starts the named gated kind for target with args through the broker.
// It joins the run until its result is recorded.
// The answer carries the recorded gate verdict and the kind's own answer, whatever the gate's verdict was.
func (r *Runner) RunKindWith(kind, target string, args GatedArgs) (BrokeredResult, error) {
	if err := r.requireBroker("RunKindWith"); err != nil {
		return BrokeredResult{}, err
	}
	ticket, err := r.broker.StartKindWith(kind, target, args)
	if err != nil {
		return BrokeredResult{}, err
	}
	return r.joinResult(ticket.RunID)
}

// RunArbiter starts the loom-arbiter kind for target through the broker and joins it until its result is recorded.
// envelopePath is the stop envelope the arbiter judges and reportPath the driver's report, empty when there is none.
func (r *Runner) RunArbiter(target, envelopePath, reportPath string) (BrokeredResult, error) {
	if err := r.requireBroker("RunArbiter"); err != nil {
		return BrokeredResult{}, err
	}
	ticket, err := r.broker.StartArbiter(target, envelopePath, reportPath)
	if err != nil {
		return BrokeredResult{}, err
	}
	return r.joinResult(ticket.RunID)
}

// Relaunch relaunches the named kind for target through the broker and joins it until its result is recorded.
func (r *Runner) Relaunch(kind, target string) (BrokeredResult, error) {
	if err := r.requireBroker("Relaunch"); err != nil {
		return BrokeredResult{}, err
	}
	ticket, err := r.broker.Relaunch(kind, target)
	if err != nil {
		return BrokeredResult{}, err
	}
	return r.joinResult(ticket.RunID)
}

// JoinRun joins the run of id, of any kind and whether it is still running or finished, until its result is recorded.
// It is the way to reach a run whose earlier join passed its cap.
func (r *Runner) JoinRun(id string) (BrokeredResult, error) {
	if err := r.requireBroker("JoinRun"); err != nil {
		return BrokeredResult{}, err
	}
	return r.joinResult(id)
}

// joinResult joins the run of id until its result is recorded and answers that result.
func (r *Runner) joinResult(id string) (BrokeredResult, error) {
	run, err := r.join(id, resultRecorded)
	if err != nil {
		return BrokeredResult{}, err
	}
	return *run.Result, nil
}

// resultRecorded reports whether run has a recorded result.
func resultRecorded(run BrokeredRun) bool {
	return run.Result != nil
}

// strandListedOrResultRecorded reports whether run has its strand listed or a recorded result.
func strandListedOrResultRecorded(run BrokeredRun) bool {
	return run.Result != nil || run.StrandGUID != ""
}

// join polls the broker's listing once a pollFloor until until holds for the run of id, and answers that run.
// A run is finished only on its recorded result, whatever its output files show.
// A run listed Ended, or absent from the listing, fails naming the id and starting it again as the way forward.
// Past the runner's join cap the error wraps ErrJoinCapPassed and names `lym shuttle join` with the id.
func (r *Runner) join(id string, until func(BrokeredRun) bool) (BrokeredRun, error) {
	deadline := r.clock.Now().Add(r.joinCap)
	for {
		listing, err := r.broker.List()
		if err != nil {
			return BrokeredRun{}, fmt.Errorf("shuttle: list brokered run %s: %w; join it again with `lym shuttle join %s`", id, err, id)
		}
		run, found := brokeredRunByID(listing.Runs, id)
		if !found {
			return BrokeredRun{}, fmt.Errorf("shuttle: brokered run %s is not in the broker's listing: it lies outside this caller's scope or its broker run record is gone; start it again from the caller that owns it", id)
		}
		if run.Ended && run.Result == nil {
			return BrokeredRun{}, fmt.Errorf("shuttle: brokered run %s ended with no recorded result: its host runner is gone; start it again", id)
		}
		if until(run) {
			return run, nil
		}
		remaining := deadline.Sub(r.clock.Now())
		if r.joinCap > 0 && remaining < pollFloor {
			return BrokeredRun{}, fmt.Errorf("%w: run %s is still held by its host runner; join it again with `lym shuttle join %s`", ErrJoinCapPassed, id, id)
		}
		r.clock.Sleep(pollFloor)
	}
}

// brokeredRunByID returns the run of id in runs.
func brokeredRunByID(runs []BrokeredRun, id string) (BrokeredRun, bool) {
	for _, run := range runs {
		if run.ID == id {
			return run, true
		}
	}
	return BrokeredRun{}, false
}

// runningMatch returns the running broker run whose output-file set equals spec's.
// A run with a recorded result, or listed Ended, never matches, so a later start of the same files starts a fresh run.
// A spec with no output file matches nothing, and several matches are refused naming every run id.
// spec's output files must already be absolute.
func (r *Runner) runningMatch(spec Spec) (BrokeredRun, bool, error) {
	if len(spec.OutputFiles) == 0 {
		return BrokeredRun{}, false, nil
	}
	listing, err := r.broker.List()
	if err != nil {
		return BrokeredRun{}, false, err
	}
	var matches []BrokeredRun
	for _, run := range listing.Runs {
		if run.Result == nil && !run.Ended && outputFilesSetEqual(run.OutputFiles, spec.OutputFiles) {
			matches = append(matches, run)
		}
	}
	switch len(matches) {
	case 0:
		return BrokeredRun{}, false, nil
	case 1:
		return matches[0], true, nil
	}
	ids := make([]string, len(matches))
	for i, match := range matches {
		ids[i] = match.ID
	}
	return BrokeredRun{}, false, fmt.Errorf("shuttle: %d running brokered runs match the same output files, refusing to pick one: %v", len(matches), ids)
}

// startBrokered starts spec through the broker, or joins the running run that has spec's output files.
// It returns the run's handle.
// It returns once the run's strand is listed or its result is recorded.
// A run that recorded a failure and no strand returns no handle, and its failure text is the error.
// So does a provider that never became ready, whose error wraps ErrNotStarted beside the Result.
// Such an error also wraps ErrSetupScreen when the start ended on a setup screen.
// A gate is a Go value no request carries, so a non-empty gate is refused.
func (r *Runner) startBrokered(spec Spec, gate GateSpec) (*Run, Result, error) {
	if len(gate) > 0 {
		return nil, Result{}, NoBrokerRequest("a gated start carries a gate no request can; start the kind with RunKind, or run the verb")
	}
	normalized, err := normalizeAttachSpec(spec, r.worktreeRoot, r.cfg)
	if err != nil {
		return nil, Result{}, err
	}
	match, found, err := r.runningMatch(normalized)
	if err != nil {
		return nil, Result{}, err
	}
	id, runDir := match.ID, ""
	if !found {
		// The broker places the run on a provider engine it names, so a spec naming none carries the default.
		normalized.Engine = r.engines.EngineName(normalized.ModelChoice)
		ticket, err := r.broker.Start(normalized)
		if err != nil {
			return nil, Result{}, err
		}
		id, runDir = ticket.RunID, ticket.RunDir
	}
	joined, err := r.join(id, strandListedOrResultRecorded)
	if err != nil {
		return nil, Result{}, err
	}
	if joined.StrandGUID == "" && joined.Result != nil {
		result, err := resultOfBrokered(joined)
		if startError := joined.Result.StartError; err == nil && startError != "" {
			result.SetupScreen = joined.Result.SetupScreen
			err = fmt.Errorf("shuttle: brokered run %s: %w; the host runner's start failed with: %s", id, result.NotStartedCause(), startError)
		}
		if err != nil {
			return nil, result, err
		}
	}
	run, err := r.brokeredRun(normalized, joined, runDir)
	return run, Result{}, err
}

// attachBrokered returns the handle of the running broker run that has spec's output files, or reports none.
// It removes nothing: the host runner runs the attach probe, superseded strands included, before it starts a run.
func (r *Runner) attachBrokered(spec Spec) (*Run, bool, error) {
	normalized, err := normalizeAttachSpec(spec, r.worktreeRoot, r.cfg)
	if err != nil {
		return nil, false, err
	}
	match, found, err := r.runningMatch(normalized)
	if err != nil || !found {
		return nil, false, err
	}
	run, err := r.brokeredRun(normalized, match, "")
	if err != nil {
		return nil, false, err
	}
	return run, true, nil
}

// brokeredRun builds the handle of the broker run listed as run, for spec.
// runDir is the shuttle runs root the broker answered, or empty.
// The run's own directory, from its result or its listed strand, replaces it.
func (r *Runner) brokeredRun(spec Spec, run BrokeredRun, runDir string) (*Run, error) {
	engine, engineName, err := r.engineFor(RunState{Engine: spec.Engine})
	if err != nil {
		return nil, err
	}
	if run.Result != nil && run.Result.RunDir != "" {
		runDir = run.Result.RunDir
	} else if run.StrandGUID != "" {
		listing, err := r.broker.List()
		if err != nil {
			return nil, err
		}
		for _, strand := range listing.Strands {
			if strand.GUID == run.StrandGUID && strand.RunDir != "" {
				runDir = strand.RunDir
			}
		}
	}
	return &Run{
		runner:     r,
		spec:       spec,
		runDir:     runDir,
		state:      RunState{RunID: run.ID, StrandGUID: run.StrandGUID, StrandName: run.StrandName, OutputFiles: spec.OutputFiles},
		engine:     engine,
		engineName: engineName,
		clock:      r.clock,
		brokered:   &brokeredHandle{id: run.ID},
	}, nil
}

// waitBrokered joins the handle's broker run until its result is recorded and maps the result.
func (run *Run) waitBrokered() (Result, error) {
	finished, err := run.runner.join(run.brokered.id, resultRecorded)
	if err != nil {
		return Result{StrandGUID: run.state.StrandGUID, RunDir: run.runDir, Engine: run.engineName}, err
	}
	result, err := resultOfBrokered(finished)
	result.Engine = run.engineName
	return result, err
}

// resultOfBrokered maps the recorded result of run onto a Result.
// A recorded error text becomes a returned error naming the run, beside the result's identity.
func resultOfBrokered(run BrokeredRun) (Result, error) {
	recorded := run.Result
	result := Result{
		Outcome:              recorded.Outcome,
		StrandGUID:           run.StrandGUID,
		RunDir:               recorded.RunDir,
		Gate:                 recorded.Gate,
		SessionID:            recorded.SessionID,
		LastAssistantMessage: recorded.LastAssistantMessage,
		APIError:             recorded.APIError,
		DeathCause:           recorded.DeathCause,
	}
	if recorded.Error != "" {
		return Result{StrandGUID: run.StrandGUID, RunDir: recorded.RunDir}, fmt.Errorf("shuttle: brokered run %s failed: %s", run.ID, recorded.Error)
	}
	return result, nil
}

// stopBrokeredStrand asks the broker to end the listed strand with GUID guid, by its full name.
// A GUID the listing lacks lies outside the caller's scope or is gone.
func (r *Runner) stopBrokeredStrand(guid string) error {
	listing, err := r.broker.List()
	if err != nil {
		return err
	}
	for _, strand := range listing.Strands {
		if strand.GUID == guid {
			return r.broker.End(strand.Name)
		}
	}
	return fmt.Errorf("%w: stop strand %s: it lies outside this caller's scope or is already gone; to stop a strand outside the scope, run the stop from a host shell, outside the tent", ErrStrandNotListed, guid)
}

// openBrokered opens a named session with no prompt through the broker and returns its strand.
func (r *Runner) openBrokered(spec OpenSpec) (OpenResult, error) {
	run, _, err := r.startBrokered(Spec{
		Role:           spec.Role,
		ModelChoice:    spec.ModelChoice,
		Segment:        spec.Segment,
		PermissionMode: spec.PermissionMode,
		Skills:         spec.Skills,
		Unawaited:      true,
	}, GateSpec{})
	if err != nil {
		return OpenResult{}, err
	}
	if run.state.StrandGUID == "" {
		return OpenResult{}, fmt.Errorf("shuttle: open: the broker's run %s ended with no strand", run.brokered.id)
	}
	return OpenResult{StrandGUID: run.state.StrandGUID, StrandName: run.state.StrandName, Engine: run.engineName}, nil
}

// BrokerReed is the ReedOps of a brokered runner.
// It answers strand status from the broker's listing.
// It refuses every operation that types into, captures, adds, holds or relaunches a pane.
type BrokerReed struct {
	broker Broker
}

// NewBrokerReed returns a BrokerReed over broker.
func NewBrokerReed(broker Broker) *BrokerReed {
	return &BrokerReed{broker: broker}
}

// Compile-time proof that *BrokerReed satisfies ReedOps.
var _ ReedOps = (*BrokerReed)(nil)

// Status answers each listed strand's GUID, name and liveness.
func (b *BrokerReed) Status() (reedengine.StatusResult, error) {
	listing, err := b.broker.List()
	if err != nil {
		return reedengine.StatusResult{}, err
	}
	strands := make([]reedengine.StrandStatus, len(listing.Strands))
	for i, strand := range listing.Strands {
		strands[i] = reedengine.StrandStatus{GUID: strand.GUID, Name: strand.Name, Live: strand.Live}
	}
	return reedengine.StatusResult{Strands: strands}, nil
}

// ResolveStrandGUID returns the GUID of the listed strand with the full name name.
func (b *BrokerReed) ResolveStrandGUID(name string) (string, error) {
	listing, err := b.broker.List()
	if err != nil {
		return "", err
	}
	for _, strand := range listing.Strands {
		if strand.Name == name {
			return strand.GUID, nil
		}
	}
	return "", fmt.Errorf("shuttle: no strand named %q in the broker's listing for this caller", name)
}

// AddStrand refuses: no broker request adds a strand.
func (b *BrokerReed) AddStrand(reedengine.AddSpec) (reedengine.Strand, error) {
	return reedengine.Strand{}, NoBrokerRequest("adding a strand")
}

// RemoveStrand refuses: only the broker's end request removes a strand.
func (b *BrokerReed) RemoveStrand(string, bool) (reedengine.Removed, error) {
	return reedengine.Removed{}, NoBrokerRequest("removing a strand")
}

// EndStrandProcess refuses: no broker request holds a strand.
func (b *BrokerReed) EndStrandProcess(string) error {
	return NoBrokerRequest("ending a strand's process")
}

// ReleaseStrandHold refuses: no broker request holds a strand.
func (b *BrokerReed) ReleaseStrandHold(string) error {
	return NoBrokerRequest("releasing a strand's hold")
}

// RelaunchStrand refuses: no broker request relaunches a bare strand.
func (b *BrokerReed) RelaunchStrand(string, reedengine.RelaunchSpec) error {
	return NoBrokerRequest("relaunching a strand")
}

// SendText refuses: no broker request types into a pane.
func (b *BrokerReed) SendText(string, string, bool) error {
	return NoBrokerRequest("typing into a pane")
}

// SendKey refuses: no broker request types into a pane.
func (b *BrokerReed) SendKey(string, string) error {
	return NoBrokerRequest("sending a key to a pane")
}

// CapturePane refuses: no broker request captures a pane.
func (b *BrokerReed) CapturePane(string) (string, error) {
	return "", NoBrokerRequest("capturing a pane")
}

// CapturePaneStyled refuses: no broker request captures a pane.
func (b *BrokerReed) CapturePaneStyled(string) (string, error) {
	return "", NoBrokerRequest("capturing a styled pane")
}

// PasteSubmit refuses: no broker request types into a pane.
func (b *BrokerReed) PasteSubmit(string, string, bool) error {
	return NoBrokerRequest("pasting into a pane")
}

// OperatorActive refuses: no broker request reads a pane's client activity.
func (b *BrokerReed) OperatorActive(string) (bool, time.Duration, error) {
	return false, 0, NoBrokerRequest("reading operator activity")
}

// SetWaitMark refuses: no broker request marks a pane.
func (b *BrokerReed) SetWaitMark(string, string, time.Time) error {
	return NoBrokerRequest("marking a pane")
}
