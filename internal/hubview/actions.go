// actions.go is the fixed table of the actions the hub view offers.
// It also checks an action's arguments against the hub's records and builds the environment of its child.

package hubview

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// ViewWhy is the reason the view gives a verb that takes one.
const ViewWhy = "the hub view"

// The names of the actions, the last segment of an action's route.
const (
	actionResume           = "resume"
	ActionCirclingContinue = "circling-continue"
	ActionCirclingAccept   = "circling-accept"
	actionGoto             = "goto"
	actionCancel           = "cancel"
	actionDecision         = "decision"
	actionAnswer           = "answer"
	actionPRContinue       = "pr-continue"
	actionOpenPane         = "open-pane"
	actionTenting          = "tenting"
	actionThrottleOn       = "throttle-on"
	actionThrottleOff      = "throttle-off"
	actionFarm             = "farm"
	actionPlacement        = "placement"
	actionRunPause         = "run-pause"
	actionRunResume        = "run-resume"
	actionRunGoto          = "run-goto"
	actionRunDecision      = "run-decision"
	actionRunCancel        = "run-cancel"
)

// worktreeAbsentRefusal refuses an action whose verb runs in a run's task worktree, which is not on this machine.
// It is formatted with the run's slug.
const worktreeAbsentRefusal = "the task worktree of %s is not on this machine; " +
	"act on it from the machine that holds it, which lym fabric pairs lists"

// sessionEnvNames are the variables a session, a tented session or a gate run sets on its processes.
// A child of an action is started without them, so its verb sees the operator's own unnamed shell.
var sessionEnvNames = []string{
	agentname.StrandNameEnv,
	agentname.ParentEnv,
	agentname.LymBinEnv,
	logger.TraceIDEnv,
	pauserecord.RunProcessEnv,
	tenting.InsideEnv,
	tenting.WorktreeEnv,
	tenting.GitShimDirEnv,
	tenting.CodeStoreEnv,
	tenting.ConfigDirEnv,
	gateslot.InheritEnv,
	gateslot.PrebuiltLymEnv,
	gaterun.EnclosingGateEnv,
	ReexecEnv,
}

// findingSeverities are the severities a finding of an answer takes, gravest first.
var findingSeverities = []string{"BLOCKING", "MEDIUM", "LOW", "NIT"}

// actionFinding is one finding of an answer, in the shape of the verb's findings file.
type actionFinding struct {
	Change   string `yaml:"change"`
	Severity string `yaml:"severity"`
}

// actionArgs are what an action's form adds to its verb.
type actionArgs struct {
	// words follow the verb's fixed words.
	words []string
	// findings are written to a file the verb is pointed at.
	findings []actionFinding
}

// actionSpec is one action of the table.
type actionSpec struct {
	// kind is the inbox kind of the item the action serves.
	// It is empty for a switch, which serves the hub and runs in its prime.
	kind InboxKind
	// onMachine marks a switch of one farm machine paired with the hub, named by the form and put after the verb.
	onMachine bool
	// onRun marks an action of the Runs layout on the run in flight the form names, whatever its inbox items.
	onRun bool
	// verb holds the fixed words of the verb.
	verb []string
	// inPrime runs the verb in the hub's prime instead of the run's task worktree.
	inPrime bool
	// args takes the verb's arguments from the form, checked against the item.
	args func(item InboxItem, form url.Values) (actionArgs, error)
}

// actionTable returns every action by its name.
func actionTable() map[string]actionSpec {
	why := []string{"--why", ViewWhy}
	withWhy := func(InboxItem, url.Values) (actionArgs, error) { return actionArgs{words: why}, nil }
	cancelArgs := func(item InboxItem, _ url.Values) (actionArgs, error) {
		return actionArgs{words: append([]string{item.Slug}, why...)}, nil
	}
	resumeVerb, gotoVerb, cancelVerb := []string{"loom", "resume"}, []string{"loom", "goto"}, []string{"batten", "cancel"}
	decisionVerb := []string{"loom", "decision", "add", "--by", "operator"}
	return map[string]actionSpec{
		actionResume: {kind: KindOperatorHalt, verb: resumeVerb, args: withWhy},
		ActionCirclingContinue: {
			kind: KindOperatorHalt, verb: []string{"loom", "circling", "continue"}, args: withWhy,
		},
		ActionCirclingAccept: {kind: KindOperatorHalt, verb: []string{"loom", "circling", "accept"}, args: withWhy},
		actionGoto:           {kind: KindOperatorHalt, verb: gotoVerb, args: gotoArgs},
		actionCancel:         {kind: KindOperatorHalt, verb: cancelVerb, inPrime: true, args: cancelArgs},
		actionDecision:       {kind: KindOperatorHalt, verb: decisionVerb, args: decisionArgs},
		actionRunPause:       {onRun: true, verb: []string{"loom", "pause", "--by", "operator"}, args: pauseArgs},
		actionRunResume:      {onRun: true, verb: resumeVerb, args: withWhy},
		actionRunGoto:        {onRun: true, verb: gotoVerb, args: gotoArgs},
		actionRunDecision:    {onRun: true, verb: decisionVerb, args: decisionArgs},
		actionRunCancel:      {onRun: true, verb: cancelVerb, inPrime: true, args: cancelArgs},
		actionAnswer:         {kind: KindAsk, verb: []string{"loom", "parent-review", "answer"}, args: answerArgs},
		actionPRContinue: {
			kind: KindPullRequest, verb: []string{"loom", "pr-continue"},
			args: func(InboxItem, url.Values) (actionArgs, error) { return actionArgs{}, nil },
		},
		// The verb runs in the session's worktree, so its window attaches to that worktree's panes.
		actionOpenPane: {
			kind: KindAsking, verb: []string{"reed", "window", "."},
			args: func(InboxItem, url.Values) (actionArgs, error) { return actionArgs{}, nil },
		},
		// The key is a confinement key, which only the hub's default layer takes.
		actionTenting: {
			verb: []string{"config", "shuttle", "--layer", "default", "--set"}, inPrime: true, args: tentingArgs,
		},
		actionThrottleOn: {
			verb: []string{"gate", "farm", "throttle", "on"}, inPrime: true, onMachine: true, args: throttleArgs,
		},
		actionThrottleOff: {
			verb: []string{"gate", "farm", "throttle", "off"}, inPrime: true, onMachine: true,
			args: func(InboxItem, url.Values) (actionArgs, error) { return actionArgs{}, nil },
		},
		actionFarm:      {verb: []string{"config", "gate", "--set"}, inPrime: true, args: farmArgs},
		actionPlacement: {verb: []string{"config", "beam", "--set"}, inPrime: true, args: placementArgs},
	}
}

// throttleKey returns the key within a hub of the throttle switch of the farm machine named machine.
func throttleKey(machine string) string {
	return "throttle:" + machine
}

// throttleArgs takes how long a throttle holds, one of throttleDurations.
func throttleArgs(_ InboxItem, form url.Values) (actionArgs, error) {
	duration, err := time.ParseDuration(form.Get("for"))
	if err != nil || !slices.Contains(throttleDurations, duration) {
		return actionArgs{}, errors.New("pick how long the throttle holds from the list")
	}
	return actionArgs{words: []string{"--for", duration.String()}}, nil
}

// farmArgs takes the value the farm switch is set to.
func farmArgs(_ InboxItem, form url.Values) (actionArgs, error) {
	value := form.Get("farm")
	if value != "true" && value != "false" {
		return actionArgs{}, errors.New("pick on or off")
	}
	return actionArgs{words: []string{gateslot.FarmEnabledKey + "=" + value, "--why", ViewWhy}}, nil
}

// placementArgs takes where the placement picker sends tier runs.
func placementArgs(_ InboxItem, form url.Values) (actionArgs, error) {
	value := form.Get("gate_host")
	if value != beamsetting.GateHostAuto && value != beamsetting.GateHostFarmFirst {
		return actionArgs{}, fmt.Errorf("pick %s or %s", beamsetting.GateHostAuto, beamsetting.GateHostFarmFirst)
	}
	return actionArgs{words: []string{beamsetting.GateHostKey + "=" + value, "--why", ViewWhy}}, nil
}

// checkMachine refuses a machine that is none of the farm machines paired with hub.
func checkMachine(hub Hub, machine string) error {
	var facts FarmFacts
	if hub.ReadFarm != nil {
		var err error
		if facts, err = hub.ReadFarm(); err != nil {
			return fmt.Errorf("the farm of this hub cannot be read: %w", err)
		}
	}
	if !slices.ContainsFunc(facts.Machines, func(row FarmMachineRow) bool { return row.Name == machine && row.Paired }) {
		return fmt.Errorf("no farm machine %q is paired with this hub; refresh the page for the ones that are", machine)
	}
	return nil
}

// checkTentingApplies refuses a write of the tenting switch of hub while its tenting state is n/a.
// The switch is read by every machine of the hub, so a write from here would reach the machines that enforce tenter.
func checkTentingApplies(hub Hub) error {
	facts, err := hub.ReadHeader()
	if err != nil {
		return fmt.Errorf("the tenting state of this hub cannot be read, so nothing was written; "+
			"way forward: clear this cause, then reload: %w", err)
	}
	if facts.TentingNotApplicable {
		return errors.New("tenting is n/a on this machine, whose kernel cannot enforce tenter, so nothing was written; " +
			"way forward: set the switch from a machine whose kernel enforces tenter")
	}
	return nil
}

// tentingArgs takes the value the tenting switch is set to.
func tentingArgs(_ InboxItem, form url.Values) (actionArgs, error) {
	value := form.Get("tenting")
	if value != "true" && value != "shim" && value != "false" {
		return actionArgs{}, errors.New("pick on, shim or off")
	}
	return actionArgs{words: []string{"tenting=" + value, "--why", ViewWhy}}, nil
}

// gotoArgs takes the row a run is sent to, which is one of its recipe's.
func gotoArgs(item InboxItem, form url.Values) (actionArgs, error) {
	to := form.Get("to")
	if !slices.Contains(item.Rows, to) {
		return actionArgs{}, fmt.Errorf("the recipe of %s has no row %s; pick a row from the list", item.Slug, to)
	}
	return actionArgs{words: []string{"--to", to, "--why", ViewWhy}}, nil
}

// pauseArgs takes whether a run pauses before or after a row, and the row, which is one of its recipe's.
func pauseArgs(item InboxItem, form url.Values) (actionArgs, error) {
	when, row := form.Get("when"), form.Get("row")
	if when != "before" && when != "after" {
		return actionArgs{}, errors.New("pick before or after")
	}
	if !slices.Contains(item.Rows, row) {
		return actionArgs{}, fmt.Errorf("the recipe of %s has no row %s; pick a row from the list", item.Slug, row)
	}
	return actionArgs{words: []string{"--" + when, row}}, nil
}

// decisionArgs takes the three texts of a decision.
func decisionArgs(_ InboxItem, form url.Values) (actionArgs, error) {
	var words []string
	for _, field := range []string{"title", "decision", "rationale"} {
		text := form.Get(field)
		if strings.TrimSpace(text) == "" {
			return actionArgs{}, errors.New("fill in " + field)
		}
		words = append(words, "--"+field, text)
	}
	return actionArgs{words: words}, nil
}

// answerArgs takes an answer to a parent ask: satisfied, or one or more findings.
func answerArgs(item InboxItem, form url.Values) (actionArgs, error) {
	words := []string{"--ask", strconv.Itoa(item.Ask)}
	if form.Get("satisfied") != "" {
		return actionArgs{words: append(words, "--satisfied")}, nil
	}
	changes, severities := form["change"], form["severity"]
	if len(changes) == 0 {
		return actionArgs{}, errors.New("fill in change")
	}
	findings := make([]actionFinding, 0, len(changes))
	for i, change := range changes {
		if strings.TrimSpace(change) == "" {
			return actionArgs{}, errors.New("fill in change")
		}
		if i >= len(severities) || !slices.Contains(findingSeverities, severities[i]) {
			return actionArgs{}, fmt.Errorf("pick a severity: %s", strings.Join(findingSeverities, ", "))
		}
		findings = append(findings, actionFinding{Change: change, Severity: severities[i]})
	}
	return actionArgs{words: words, findings: findings}, nil
}

// actionRequest is one action with its arguments checked, ready to run.
type actionRequest struct {
	name string
	// slug is the run the action acts on.
	slug string
	// owner is who the child's process record is registered under.
	owner string
	// key is the item's key within its hub.
	key string
	// dir is the worktree the verb runs in.
	dir      string
	args     []string
	findings []actionFinding
}

// itemKey names one inbox item within its hub; ask is 0 for any item but an ask.
func itemKey(kind InboxKind, slug string, ask int) string {
	return fmt.Sprintf("%s/%s/%d", kind, slug, ask)
}

// key returns the item's key within its hub, which names an asking session by its run and strand.
func (i InboxItem) key() string {
	if i.Kind == KindAsking {
		return fmt.Sprintf("%s/%s/%s", i.Kind, i.Slug, i.Strand)
	}
	return itemKey(i.Kind, i.Slug, i.Ask)
}

// runActionKey names the actions of the Runs layout on the run of slug within its hub.
func runActionKey(slug string) string {
	return "run/" + slug
}

// checkAction returns the request of the action name over the posted form.
// It checks every argument against the hub's records, and each refusal names its way forward.
func checkAction(name string, hub Hub, form url.Values) (actionRequest, error) {
	table := actionTable()
	spec, known := table[name]
	if !known {
		return actionRequest{}, fmt.Errorf("no action %s; the actions are %s",
			name, strings.Join(slices.Sorted(maps.Keys(table)), ", "))
	}
	if spec.onRun {
		return checkRunAction(name, spec, hub, form)
	}
	if spec.kind == "" {
		args, err := spec.args(InboxItem{}, form)
		if err != nil {
			return actionRequest{}, err
		}
		key, words := name, args.words
		if name == actionTenting {
			if err := checkTentingApplies(hub); err != nil {
				return actionRequest{}, err
			}
		}
		if spec.onMachine {
			machine := form.Get("machine")
			if err := checkMachine(hub, machine); err != nil {
				return actionRequest{}, err
			}
			key, words = throttleKey(machine), append([]string{machine}, words...)
		}
		return actionRequest{
			name: name, owner: runproc.HubOwner, key: key, dir: hub.Prime,
			args: append(slices.Clone(spec.verb), words...),
		}, nil
	}
	runs, err := hub.runs()
	if err != nil {
		return actionRequest{}, fmt.Errorf("the runs of this hub cannot be read: %w", err)
	}
	slug := form.Get("slug")
	items := slices.DeleteFunc(InboxItems(runs), func(item InboxItem) bool {
		if item.Kind != spec.kind || item.Slug != slug {
			return true
		}
		// A session of the hub's prime belongs to no run, so its item has no slug and is named by its strand.
		if spec.kind == KindAsking {
			return item.Strand != form.Get("strand")
		}
		return slug == ""
	})
	if len(items) == 0 {
		if spec.kind == KindAsking {
			return actionRequest{}, fmt.Errorf("no asking item of the session %s waits now; refresh the page for the items that do", form.Get("strand"))
		}
		return actionRequest{}, fmt.Errorf("no %s item of the run %s waits now; refresh the page for the items that do", spec.kind, slug)
	}
	item := items[0]
	// A run another machine owns takes no action here, whatever the form holds.
	if refusal := item.ownerRefusal(); refusal != "" {
		return actionRequest{}, errors.New(refusal)
	}
	if spec.kind == KindAsk {
		ask := form.Get("ask")
		at := slices.IndexFunc(items, func(item InboxItem) bool { return item.Latest && strconv.Itoa(item.Ask) == ask })
		if at < 0 {
			return actionRequest{}, fmt.Errorf(
				"the run %s has no open ask %s that takes an answer, which only its latest ask does; refresh the page for it", slug, ask)
		}
		item = items[at]
	}
	// The directory comes first: a run with no task worktree here has no rows to check an argument against.
	dir, err := actionDir(hub, spec, slug)
	if err != nil {
		return actionRequest{}, err
	}
	args, err := spec.args(item, form)
	if err != nil {
		return actionRequest{}, err
	}
	owner := slug
	if slug == "" {
		owner = runproc.HubOwner
	}
	return actionRequest{
		name: name, slug: slug, owner: owner, key: item.key(), dir: dir,
		args: append(slices.Clone(spec.verb), args.words...), findings: args.findings,
	}, nil
}

// checkRunAction returns the request of a run action over the posted form, checked against the run in flight it names.
func checkRunAction(name string, spec actionSpec, hub Hub, form url.Values) (actionRequest, error) {
	runs, err := hub.runs()
	if err != nil {
		return actionRequest{}, fmt.Errorf("the runs of this hub cannot be read: %w", err)
	}
	slug := form.Get("slug")
	at := slices.IndexFunc(runs, func(run HubRun) bool { return run.Slug == slug && slug != "" && run.InFlight() })
	if at < 0 {
		return actionRequest{}, fmt.Errorf("no run %s of this hub is in flight; refresh the page for the runs that are", slug)
	}
	run := runs[at]
	item := InboxItem{Slug: slug, Rows: run.Rows}
	if run.OwnedElsewhere {
		item.Owner, item.AdoptSubject = run.Owner, run.AdoptSubject
	}
	// A run another machine owns takes no action here, whatever the form holds.
	if refusal := item.ownerRefusal(); refusal != "" {
		return actionRequest{}, errors.New(refusal)
	}
	// The directory comes first: a run with no task worktree here has no rows to check an argument against.
	dir, err := actionDir(hub, spec, slug)
	if err != nil {
		return actionRequest{}, err
	}
	args, err := spec.args(item, form)
	if err != nil {
		return actionRequest{}, err
	}
	return actionRequest{
		name: name, slug: slug, owner: slug, key: runActionKey(slug), dir: dir,
		args: append(slices.Clone(spec.verb), args.words...),
	}, nil
}

// actionDir returns the worktree an action's verb on the run of slug runs in: the hub's prime or the run's task worktree.
// An empty slug is an item of the hub's prime, whose verb runs there.
func actionDir(hub Hub, spec actionSpec, slug string) (string, error) {
	if spec.inPrime || slug == "" {
		return hub.Prime, nil
	}
	if hub.WorktreeOf != nil {
		if dir, found := hub.WorktreeOf(slug); found {
			return dir, nil
		}
	}
	return "", fmt.Errorf(worktreeAbsentRefusal, slug)
}

// childEnv returns environ without the variables of a session, a tented session or a gate run.
func childEnv(environ []string) []string {
	dropped := append(slices.Clone(sessionEnvNames), gateslot.FarmRunEnvNames()...)
	return slices.DeleteFunc(slices.Clone(environ), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return slices.Contains(dropped, name) || strings.HasPrefix(name, gaterun.ChildMarkerPrefix)
	})
}
