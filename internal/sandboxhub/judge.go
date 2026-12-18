// judge.go holds the typed request of a row of the table, the host facts it is judged on,
// and the judge that admits or refuses it and builds the admitted child's argv.

package sandboxhub

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/creelconfig"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// Request is one call of a row of the table, as its caller sends it.
// It carries typed fields alone, never an argv, an environment, a directory or a key.
type Request struct {
	// Target is the shortname of the sandbox hub.
	Target string
	// Row is the row's verb path, such as "board get".
	Row string
	// Slug names a task worktree of the sandbox, for a row that takes one.
	Slug string
	// Payload is the row's one positional: a board verb's JSON, a config module, or the path the records row prints.
	Payload string
	// Flags are the values of the flags the request gives, in order.
	Flags []FlagValue
}

// FlagValue is one flag of a request with its value; a switch's value is true or false.
type FlagValue struct {
	Name  string
	Value string
}

// Facts are what the host read for a request, each beside the error its read failed with.
// A read the judge does not reach for the request may be left zero.
type Facts struct {
	// Sandboxes is creel.sandbox_hubs of the caller's hub.
	Sandboxes    []string
	SandboxesErr error
	// HubPath is the path this machine records the target hub at.
	HubPath    string
	HubPathErr error
	// TaskWorktrees names the task worktrees the target hub's fabric lists on this machine.
	TaskWorktrees    []string
	TaskWorktreesErr error
	// Tenting is the tenting state of the target hub's prime.
	Tenting    shuttleengine.TentingState
	TentingErr error
}

// Admission is a request the judge admitted, with what the runner needs to answer it.
type Admission struct {
	// Target is the sandbox's shortname, and HubPath the path this machine records it at.
	Target  string
	HubPath string
	// Row is the row the request takes.
	Row Row
	// Slug names the task worktree the row runs in or reads, empty for a row of the prime with no slug.
	Slug string
	// Args is the child's argv after the lym binary, empty for a row answered in process.
	Args []string
	// RecordsPath is the path the records row prints, empty to list its files.
	RecordsPath string
}

// Admit reads the host facts for req on this machine and judges req from caller, the placed strand name, on them.
func Admit(caller string, req Request) (Admission, error) {
	return Judge(caller, req, ReadFacts(caller, req))
}

// Judge admits req from caller, a strand name, on facts, or refuses it naming the way forward.
// It runs nothing and reads nothing but the config modules' specs.
func Judge(caller string, req Request, facts Facts) (Admission, error) {
	row, err := rowOf(req)
	if err != nil {
		return Admission{}, err
	}
	if err := judgeCaller(caller, row, req.Target, facts); err != nil {
		return Admission{}, err
	}
	if facts.HubPathErr != nil {
		// The machine record's refusal of a shortname several hubs read names its own way forward.
		if errors.Is(facts.HubPathErr, hubregistry.ErrSharedShortname) {
			return Admission{}, fmt.Errorf("sandbox: find the hub %s on this machine: %w", req.Target, facts.HubPathErr)
		}
		return Admission{}, fmt.Errorf("sandbox: find the hub %s on this machine: %w; way forward: name a hub this machine records under that shortname", req.Target, facts.HubPathErr)
	}
	// The flags are judged first: a refused flag may have taken the word the row's positional needs.
	checks := []func() error{
		func() error { return judgeFlags(row, req.Flags) },
		func() error { return judgeShape(row, req) },
		func() error { return judgeSlug(row, req, facts) },
		func() error { return judgeRecordsPath(row, req.Payload) },
		func() error { return judgeConfigRead(row, req.Flags) },
		func() error { return judgeTenting(row, req, facts) },
	}
	for _, check := range checks {
		if err := check(); err != nil {
			return Admission{}, err
		}
	}
	if row.Writes && row.ID == configRowID {
		if err := judgeConfigWrite(req.Target, req.Payload, req.Flags); err != nil {
			return Admission{}, err
		}
	}
	admission := Admission{Target: req.Target, HubPath: facts.HubPath, Row: row, Slug: req.Slug}
	if row.Place == PlaceInProcess {
		admission.RecordsPath = req.Payload
		return admission, nil
	}
	admission.Args = childArgs(row, req)
	return admission, nil
}

// rowOf answers the row req names; the config verb's write row is the one for a request that sets or unsets a key.
func rowOf(req Request) (Row, error) {
	writes := slices.ContainsFunc(req.Flags, func(flag FlagValue) bool { return flag.Name == flagSet || flag.Name == flagUnset })
	var candidates []Row
	for _, row := range table {
		if row.ID == req.Row {
			candidates = append(candidates, row)
		}
	}
	switch len(candidates) {
	case 0:
		return Row{}, fmt.Errorf("sandbox: no row of the table is %q; way forward: pick a row `lym sandbox --help` lists", req.Row)
	case 1:
		return candidates[0], nil
	}
	for _, row := range candidates {
		if row.Writes == writes {
			return row, nil
		}
	}
	return candidates[0], nil
}

// judgeCaller refuses a caller whose own hub is target, or that is no run session of a hub listing target.
// On a row an orch sends it also admits an orch of a hub listing target.
func judgeCaller(caller string, row Row, target string, facts Facts) error {
	listKey := creelconfig.KeyName(creelconfig.SandboxHubsKey)
	permitted, err := permits(caller, target, row.OrchSends, func(string) ([]string, error) { return facts.Sandboxes, facts.SandboxesErr })
	if errors.Is(err, hubregistry.ErrUnresolved) {
		return fmt.Errorf("sandbox: read %s of the caller's hub: %w", listKey, err)
	}
	if err != nil {
		return fmt.Errorf("sandbox: read %s of the caller's hub: %w; way forward: fix that hub's config file the error names, then re-run", listKey, err)
	}
	if permitted {
		return nil
	}
	name, err := agentname.Parse(caller)
	switch {
	case target == "":
		return fmt.Errorf("sandbox: the request names no sandbox hub; way forward: name a shortname that %s of your hub lists", listKey)
	case err != nil || !sessionAdmitted(name, row.OrchSends):
		return fmt.Errorf("sandbox: the caller %q is no run session of a hub, and only a run session drives its hub's sandboxes, "+
			"bar an orch of that hub, which sends %s alone; way forward: run the verb itself in the prime of the hub %s",
			caller, strings.Join(OrchRows(), ", "), target)
	case name.Shortname == target:
		return fmt.Errorf("sandbox: %s is the caller's own hub, which is never its own sandbox; way forward: run the verb itself, or ask your parent session to", target)
	}
	return fmt.Errorf("sandbox: %s of the hub %s does not list %s; way forward: name a hub the list holds, or ask the operator to add %s to it", listKey, name.Shortname, target, target)
}

// judgeShape refuses a request whose slug or payload the row does not take, or lacks one the row needs.
func judgeShape(row Row, req Request) error {
	if err := judgeNeed(row, "slug", row.Slug, req.Slug, req.Target); err != nil {
		return err
	}
	return judgeNeed(row, "payload", row.Payload, req.Payload, req.Target)
}

// judgeNeed refuses a positional called what, given as value, that need refuses.
func judgeNeed(row Row, what string, need Need, value, target string) error {
	switch {
	case need == NeedNone && value != "":
		return fmt.Errorf("sandbox: the row %s takes no %s, and %q was given; way forward: run `lym sandbox %s %s`", row.ID, what, value, target, row.usage())
	case need == NeedRequired && value == "":
		return fmt.Errorf("sandbox: the row %s needs a %s; way forward: run `lym sandbox %s %s`", row.ID, what, target, row.usage())
	}
	return nil
}

// fileFlagSuffix ends the name of a flag that names a file a verb reads.
const fileFlagSuffix = "-file"

// judgeFlags refuses a flag that names a file, a flag the row does not declare, a repeat of a flag given once,
// and a switch whose value is neither true nor false.
func judgeFlags(row Row, flags []FlagValue) error {
	seen := map[string]bool{}
	for _, flag := range flags {
		if strings.HasSuffix(flag.Name, fileFlagSuffix) {
			return fmt.Errorf("sandbox: --%s names a file or reads standard input, which no row admits; way forward: give its content as the row's payload", flag.Name)
		}
		spec, declared := row.flag(flag.Name)
		if !declared {
			return fmt.Errorf("sandbox: the row %s admits no --%s; way forward: run it as `%s`", row.ID, flag.Name, row.usage())
		}
		if seen[flag.Name] && spec.Kind != FlagRepeated {
			return fmt.Errorf("sandbox: --%s is given twice, and the row %s takes it once; way forward: give it once", flag.Name, row.ID)
		}
		seen[flag.Name] = true
		if spec.Kind == FlagSwitch && flag.Value != "true" && flag.Value != "false" {
			return fmt.Errorf("sandbox: --%s is a switch, and %q is neither true nor false; way forward: give it with no value", flag.Name, flag.Value)
		}
	}
	return nil
}

// judgeSlug refuses a slug that is no plain name of a task worktree the sandbox's fabric lists on this machine.
// It judges the name before any path is built from it.
func judgeSlug(row Row, req Request, facts Facts) error {
	if row.Slug == NeedNone || req.Slug == "" {
		return nil
	}
	wayForward := fmt.Sprintf("way forward: find a started task's slug with `lym sandbox %s board list`", req.Target)
	if !isPlainName(req.Slug) {
		return fmt.Errorf("sandbox: the slug %q is no plain name; only a started task's slug is admitted; %s", req.Slug, wayForward)
	}
	if facts.TaskWorktreesErr != nil {
		return fmt.Errorf("sandbox: list the task worktrees of %s: %w; way forward: re-run once the sandbox's worktrees read", req.Target, facts.TaskWorktreesErr)
	}
	if !slices.Contains(facts.TaskWorktrees, req.Slug) {
		return fmt.Errorf("sandbox: %s has no task worktree %q on this machine; only a started task's slug is admitted; %s", req.Target, req.Slug, wayForward)
	}
	return nil
}

// isPlainName reports whether name is one path step that leaves no directory: no separator, and not dot or dot-dot.
func isPlainName(name string) bool {
	return name != "" && name != "." && !strings.Contains(name, "..") && !strings.ContainsAny(name, `/\`)
}

// judgeConfigRead refuses a config read row that names neither print nor resolved, which would open an editor.
func judgeConfigRead(row Row, flags []FlagValue) error {
	if row.ID != configRowID || row.Writes {
		return nil
	}
	if slices.ContainsFunc(flags, func(flag FlagValue) bool {
		return (flag.Name == flagPrint || flag.Name == flagResolved) && flag.Value == "true"
	}) {
		return nil
	}
	return fmt.Errorf("sandbox: a config row names none of --%s, --%s, --%s and --%s, so it would open an editor; way forward: add --%s or --%s to read, or --%s or --%s to write",
		flagPrint, flagResolved, flagSet, flagUnset, flagPrint, flagResolved, flagSet, flagUnset)
}

// judgeTenting refuses a write row unless the tenting of the sandbox's prime is on, bar the request that turns it on.
func judgeTenting(row Row, req Request, facts Facts) error {
	if !row.Writes || (facts.TentingErr == nil && facts.Tenting == shuttleengine.TentingOn) || isTentingOnRequest(req) {
		return nil
	}
	state := string(facts.Tenting)
	if facts.TentingErr != nil {
		state = "unreadable: " + facts.TentingErr.Error()
	}
	return fmt.Errorf("sandbox: the row %s writes, and a write reaches %s only while the tenting of its prime is on, which it is not (%s); way forward: turn it on with `lym sandbox %s config %s --%s %s=true --%s %s --%s <reason>`, then re-run",
		row.ID, req.Target, state, req.Target, shuttleModule(), flagSet, tentingKey, flagLayer, configengine.LayerDefault, flagWhy)
}

// childArgs builds the child's argv after the lym binary.
// It is the row's verb path and the request's flags, then `--`, then the positionals the row's verb takes.
// So no caller text parses as a flag.
func childArgs(row Row, req Request) []string {
	args := strings.Fields(row.ID)
	for _, flag := range req.Flags {
		args = append(args, "--"+flag.Name+"="+flag.Value)
	}
	args = append(args, "--")
	if req.Payload != "" {
		args = append(args, req.Payload)
	}
	if row.SlugIsArgument && req.Slug != "" {
		args = append(args, req.Slug)
	}
	return args
}

// ReadFacts reads on this machine what Judge needs for req from caller, a strand name.
// It reads the caller's sandbox list only for a run session, or for an orch on a row an orch sends.
// It reads the target's worktrees and tenting only once that list permits the target.
// It checks that the Bolt record of the hub the machine records under the target reads that shortname.
// A read that fails is kept as its fact's error, for Judge to refuse with.
func ReadFacts(caller string, req Request) Facts {
	var facts Facts
	orchAdmitted := OrchMaySend(req.Row)
	name, err := agentname.Parse(caller)
	if err != nil || !sessionAdmitted(name, orchAdmitted) {
		return facts
	}
	target := req.Target
	facts.Sandboxes, facts.SandboxesErr = recordedSandboxes(name.Shortname)
	sandboxesOf := func(string) ([]string, error) { return facts.Sandboxes, facts.SandboxesErr }
	if permitted, _ := permits(caller, target, orchAdmitted, sandboxesOf); !permitted {
		return facts
	}
	facts.HubPath, facts.HubPathErr = recordedHub(target)
	if facts.HubPathErr != nil {
		return facts
	}
	if shortname, _ := fabricengine.ReadShortname(fabriclayout.BoltDir(facts.HubPath)); shortname != target {
		facts.HubPathErr = fmt.Errorf("the machine record holds the hub %s at %s, whose Bolt record reads the shortname %q", target, facts.HubPath, shortname)
		return facts
	}
	prime, err := primeOf(facts.HubPath)
	if err != nil {
		facts.TaskWorktreesErr, facts.TentingErr = err, err
		return facts
	}
	facts.TaskWorktrees, facts.TaskWorktreesErr = taskWorktrees(prime)
	facts.Tenting, facts.TentingErr = tentingState(prime)
	return facts
}

// primeOf answers the location of the prime worktree of the hub at hubPath, named for the repository the hub holds.
func primeOf(hubPath string) (*lymcwd.Location, error) {
	return lymcwd.NamedWorktree(hubPath, strings.TrimSuffix(filepath.Base(hubPath), fabriclayout.HubSuffix))
}

// taskWorktrees answers the names of the worktrees the fabric of prime's hub lists, the prime left out.
func taskWorktrees(prime *lymcwd.Location) ([]string, error) {
	entries, err := fabricengine.List(prime.AnchorPath())
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		if !entry.Main {
			names = append(names, filepath.Base(filepath.Clean(filepath.FromSlash(entry.Path))))
		}
	}
	return names, nil
}

// tentingState answers the tenting state the shuttle config of prime resolves to on this machine.
func tentingState(prime *lymcwd.Location) (shuttleengine.TentingState, error) {
	cfg, err := shuttleengine.LoadConfig(fabricengine.ConfigDirs(prime), shuttleModule())
	if err != nil {
		return "", shuttleengine.TentingUnreadable(err)
	}
	return cfg.TentingState(), nil
}
