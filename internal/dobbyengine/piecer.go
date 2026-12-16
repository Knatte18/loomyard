// piecer.go implements the dobby's piecer, a cold agent it starts under full autonomy in place of waking the orch.
// It takes each run notice, bar a quiet one held back for the dobby's nudge, and each chase of an operational stop.
// It also settles the piecers in flight: a settled stop records a lym-settle event with the piecer as actor.
// A stop the piecer escalates or leaves past its deadline goes on to the orch, unless its run has moved on.

package dobbyengine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/editdirective"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/parentdirective"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

const (
	// PiecerRole is the agent-name role of a piecer's strand.
	PiecerRole = agentname.RolePiecer
	// piecerStencilName is the registered name of the piecer's opening stencil.
	piecerStencilName = "beam-template-piecer"
	// piecerVerdictFile is the file in a piecer's attempt directory that the piecer writes its verdict to.
	piecerVerdictFile = "verdict.yaml"
	// piecerLinePrefix opens the line the orch gets for a stop a piecer settled while lym settles wake it.
	piecerLinePrefix = "[dobby piecer]"
	// piecerPostAttempts is how many probe ticks try a line a piecer's stop owes the orch before it is dropped.
	piecerPostAttempts = 3
	// piecerContextCap is the most tokens a piecer's context holds.
	// The provider compacts the session before its context reaches the cap, so a piecer stays under 100k tokens.
	piecerContextCap = 100_000
	// piecerNudgeWaitCeiling is the longest the nudge verb waits for a reply.
	// The piecer runs the verb in the foreground, where its tool kills a command after one hour,
	// so the wait ends in time for the command to print its outcome.
	piecerNudgeWaitCeiling = 55 * time.Minute
)

// The verdicts a piecer writes.
const (
	// piecerSettled is a stop the piecer settled with the verbs open to it.
	piecerSettled = "settled"
	// piecerEscalate is a stop the piecer hands on to the orch with a question.
	piecerEscalate = "escalate"
	// piecerVerbNone is the verb of a settled verdict that needed no verb, such as a usage limit that resets on its own.
	piecerVerbNone = "none"
)

// piecerStallKinds are the chased stalls a piecer takes: the operational stops of a run's child.
// A halt handed to the orch is a stop a settler above the piecer could not settle,
// and an agent's open question asks for a content call, so both stay with the orch.
var piecerStallKinds = []string{
	stallKindDriver, stallKindArbiter, stallKindUnsettled, stallKindIdle, stallKindGate, stallKindVerify, stallKindOverrun,
}

// piecerVerb is one verb a piecer may run.
// It holds the verb's name, the settlement-table row that decides it, and how the prompt words it.
// The wording's %[1]s is the run's task worktree, %[2]s its slug and %[3]s how long the nudge verb waits for a reply.
type piecerVerb struct {
	name   string
	action stopclass.Action
	how    string
}

// piecerVerbs are the piecer's verbs, in the order the prompt lists them.
var piecerVerbs = []piecerVerb{
	{"resume", stopclass.ActionPiecerResume, "`env -C %[1]s lym loom resume --why \"<why>\"` wakes the run's halted driver, or re-steps a halted run that has none."},
	{"respawn", stopclass.ActionPiecerRespawn, "`env -C %[1]s lym loom start` brings a dead driver back; `lym tender revive %[2]s` gives each session of the run stalled on an API error its carry-on line."},
	{"nudge", stopclass.ActionPiecerNudge, "`lym creel post --wait-reply --timeout %[3]s <agent> \"<text>\"` asks an agent of the run for its state, or tells it to carry on, and prints its reply, or that none came within %[3]s; it never answers a question about the run's content or design."},
	{"goto", stopclass.ActionPiecerGoto, "`env -C %[1]s lym loom goto --to <row> --why \"<why>\"` moves a halted run back onto the row it stands at or an earlier one and leaves it paused for a resume."},
	{"hold", stopclass.ActionPiecerHold, "`lym tender pause %[2]s --hold \"<why>\"` holds the run when no other verb settles the stop and the run must not go on."},
}

// PiecerDeps are the seams of the piecer, which the hub wiring gives to every dobby.
// A nil Shuttle, Resolve, Level or KeepWarmCap starts no piecer,
// and every run notice and chase goes to the orch as before.
type PiecerDeps struct {
	// Shuttle starts and stops the piecers, naming the strand each start launches.
	Shuttle NamedAgentShuttle
	// Resolve resolves beam.piecer's model-spec to the model choice a piecer launches with.
	Resolve func(spec string) (shuttleengine.ModelChoice, error)
	// Level reads the beam.autonomy level of the run slug; a failed read is an error, never a level.
	Level func(slug string) (AutonomyLevel, error)
	// KeepWarmCap is the longest a piecer on engine may block on one wait and keep its prompt cache warm;
	// zero means the engine keeps nothing warm.
	KeepWarmCap func(engine string) time.Duration
}

// StopPlace is where a run's child stood when a piecer started on one of its stops.
// A child read at another place has moved on, and the stop is stale.
type StopPlace struct {
	State      string `json:"state"`
	Row        string `json:"row"`
	HistoryLen int    `json:"history_len"`
	Repeats    int    `json:"repeats"`
}

// PiecerState is one piecer in flight, kept in the state record so a restarted dobby settles it.
type PiecerState struct {
	// Slug is the run whose stop the piecer settles.
	Slug string `json:"slug"`
	// Key is the stop's key: the run notice's episode key or the chased stall's key.
	Key string `json:"key"`
	// Class is the event class of the stop's line, run-notice or chase.
	Class string `json:"class"`
	// Line is the line the orch gets when the piecer does not settle the stop.
	Line string `json:"line"`
	// Place is where the run's child stood when the piecer started.
	Place StopPlace `json:"place"`
	// Verbs names the verbs the settlement table opened to the piecer.
	Verbs []string `json:"verbs,omitempty"`
	// StrandGUID is the piecer's strand, and Strand its full agent name.
	// A tender verb the piecer runs finds by that name the one run it may act on.
	StrandGUID string `json:"strand_guid,omitempty"`
	Strand     string `json:"strand,omitempty"`
	// Dir is the piecer's attempt directory, which holds its verdict.
	Dir string `json:"dir"`
	// Deadline is when the piecer is due to have written its verdict, before its waits at a usage limit move it.
	Deadline time.Time `json:"deadline"`
	// OwedLine is the line the orch is still owed once the piecer ended without settling the stop; empty while none is.
	OwedLine string `json:"owed_line,omitempty"`
	// Attempts counts the probe ticks that tried to post OwedLine.
	Attempts int `json:"attempts,omitempty"`
}

// piecerStop is one stop the dobby offers a piecer.
type piecerStop struct {
	slug  string
	key   string
	class string
	line  string
	child ChildReading
}

// PiecerVerdict is what a piecer writes to its verdict file.
type PiecerVerdict struct {
	// Verdict is settled or escalate.
	Verdict string `yaml:"verdict"`
	// Verb is the last verb a settled verdict ran, or none.
	Verb string `yaml:"verb"`
	// Why is the reason for the verdict, which the event record keeps.
	Why string `yaml:"why"`
	// Question is what an escalate asks the orch.
	Question string `yaml:"question"`
}

// PiecerPromptInput carries what the piecer stencil's markers are filled from.
type PiecerPromptInput struct {
	// Slug is the run whose stop the piecer settles, and PairDir its task worktree.
	Slug    string
	PairDir string
	// Class words the kind of stop: a run notice or a chase.
	Class string
	// Line is the stop's line as the orch would read it.
	Line string
	// Verbs are the verbs the settlement table opened, each a markdown list item naming its commands.
	Verbs string
	// VerbNames names the verbs a settled verdict may record.
	VerbNames string
	// VerdictPath is the one file the piecer writes.
	VerdictPath string
	// Parent is the name of the nearest live orch, empty when there is none.
	Parent string
}

// PiecerPrompt composes a piecer's launch prompt for the engine named engine.
// It reads the piecer stencil from stencilsDir at call time, with its engine blocks worded for engine.
// It fills the stencil's markers from in.
// The hand-back parent directive names in.Parent, since the verdict file is the piecer's channel to the orch.
// A stencil read or fill error is returned wrapped with the stencil's name.
func PiecerPrompt(stencilsDir, engine string, in PiecerPromptInput) (string, error) {
	directive, err := parentdirective.HandBack(stencilsDir, in.Parent)
	if err != nil {
		return "", err
	}
	editDirective, err := editdirective.Directive(stencilsDir, engine)
	if err != nil {
		return "", err
	}
	template, err := stencilstore.ReadForEngine(stencilsDir, engine, piecerStencilName)
	if err != nil {
		return "", fmt.Errorf("dobby: piecer prompt: read stencil %q: %w", piecerStencilName, err)
	}
	filled, err := stencil.Fill(template, map[string]string{
		"slug":                     in.Slug,
		"pair_dir":                 in.PairDir,
		"stop_class":               in.Class,
		"stop_line":                in.Line,
		"verbs":                    in.Verbs,
		"verb_names":               in.VerbNames,
		"verdict_path":             in.VerdictPath,
		parentdirective.MarkerName: directive,
		editdirective.MarkerName:   editDirective,
	})
	if err != nil {
		return "", fmt.Errorf("dobby: piecer prompt: fill stencil %q: %w", piecerStencilName, err)
	}
	return string(filled), nil
}

// PiecerSpec composes the shuttle spec a piecer launches from.
// PromptEngine is engine, the engine the prompt was rendered for, which must be the one model resolves to.
// OutputFiles holds verdictPath alone, and ConfigRole is the piecer role, whose skills come from agents.yaml.
// Segment is the coordinator, since the piecer acts for the run's driver, and the session is autonomous.
// ContextCap keeps the session's context under 100k tokens, whatever model beam.piecer names.
func PiecerSpec(prompt, verdictPath, engine string, model shuttleengine.ModelChoice, timeout time.Duration) shuttleengine.Spec {
	return shuttleengine.Spec{
		Prompt:       prompt,
		PromptEngine: engine,
		ConfigRole:   agentconfig.RolePiecer,
		OutputFiles:  []string{verdictPath},
		ModelChoice:  model,
		Timeout:      timeout,
		ContextCap:   piecerContextCap,
		Role:         PiecerRole,
		Segment:      segmentcolor.Coordinator,
	}
}

// offerPiecer starts a piecer on stop when the settlement table gives the stop to one at the run's level.
// It reports whether the piecer took the stop, so the caller sends no line for it.
// A piecer already in flight for the stop takes it again, and a stop whose run has moved on is dropped as taken.
// Any failure to start reports false, so the stop goes to the orch as before.
func (d *daemon) offerPiecer(ctx context.Context, now time.Time, stop piecerStop) bool {
	seams := d.deps.Piecer
	if seams.Shuttle == nil || seams.Resolve == nil || seams.Level == nil || seams.KeepWarmCap == nil || stop.child.PairDir == "" {
		return false
	}
	level, err := seams.Level(stop.slug)
	if stopclass.Decide(stopclass.ActionPiecerStart, stopclass.Reading{Level: level, Read: err == nil}) != stopclass.VerdictLym {
		return false
	}
	verbs := piecerVerbsAt(level)
	if len(verbs) == 0 {
		return false
	}
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		d.piecerFailures.Fail("state", "dobbyengine: the state record is unreadable; the stop goes to the orch", "slug", stop.slug, "error", err)
		return false
	}
	d.piecerFailures.Recover("state", "dobbyengine: the state record reads again for the piecer", "slug", stop.slug)
	if slices.ContainsFunc(current.Piecers, func(p PiecerState) bool { return p.Slug == stop.slug && p.Key == stop.key }) {
		return true
	}
	if moved, read := d.stopMovedOn(stop.slug, placeOf(stop.child)); read && moved {
		d.logLine(now, fmt.Sprintf("dropped the stale stop %s of %s: its run has moved on", stop.key, stop.slug))
		return true
	}
	if err := d.startPiecer(now, stop, verbs); err != nil {
		d.piecerFailures.Fail("start", "dobbyengine: a piecer did not start; the stop goes to the orch", "slug", stop.slug, "key", stop.key, "error", err)
		return false
	}
	d.piecerFailures.Recover("start", "dobbyengine: piecers start again", "slug", stop.slug)
	return true
}

// piecerVerbsAt returns the verbs whose settlement-table row gives them to lym at level.
func piecerVerbsAt(level AutonomyLevel) []piecerVerb {
	var open []piecerVerb
	for _, verb := range piecerVerbs {
		if lymActs(verb.action, level) {
			open = append(open, verb)
		}
	}
	return open
}

// piecerTakesStall reports whether a chase of stall at stop goes to a piecer.
// Only an operational stall of a run's child does; a batten run's own stop is settled from the prime.
func piecerTakesStall(stop knockOffStop, stall StallState) bool {
	return !stop.battenRun && slices.Contains(piecerStallKinds, stall.Kind)
}

// placeOf returns where child stands.
func placeOf(child ChildReading) StopPlace {
	return StopPlace{State: child.State, Row: child.CurrentProducer, HistoryLen: child.HistoryLen, Repeats: child.LastRepeats}
}

// stopMovedOn reports whether the child of slug stands elsewhere than place, or no longer has a status file.
// read is false when the child does not read, and the stop is then kept.
func (d *daemon) stopMovedOn(slug string, place StopPlace) (moved, read bool) {
	child, found, err := d.deps.RunNotices.ReadChild(slug)
	if err != nil {
		return false, false
	}
	return !found || placeOf(child) != place, true
}

// startPiecer launches a piecer on stop with verbs open to it and records it in the state record.
// It reads beam.piecer and beam.piecer_timeout_min from the dobby's own beam.yaml at each start,
// so a change of model takes effect on the next stop.
// A record that cannot be written ends the piecer again, so no unrecorded piecer is left running.
func (d *daemon) startPiecer(now time.Time, stop piecerStop, verbs []piecerVerb) error {
	seams := d.deps.Piecer
	cfg, err := d.deps.LoadConfig()
	if err != nil {
		return fmt.Errorf("load beam.yaml for the piecer's model: %w", err)
	}
	choice, err := seams.Resolve(cfg.Piecer)
	if err != nil {
		return fmt.Errorf("resolve the piecer's model %q: %w", cfg.Piecer, err)
	}
	engine, err := seams.Shuttle.EngineName(choice)
	if err != nil {
		return fmt.Errorf("resolve the piecer's engine: %w", err)
	}
	orch := ""
	if d.deps.NearestOrch != nil {
		if orch, err = d.deps.NearestOrch(); err != nil {
			return fmt.Errorf("read the nearest live orch: %w", err)
		}
	}
	dir := filepath.Join(d.geom.PiecerDir, stop.slug+"-"+pathSafe(stop.key))
	// A directory left by an earlier piecer on the same stop holds its verdict, which this piecer must not be read as.
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	verdictPath := filepath.Join(dir, piecerVerdictFile)
	timeout := time.Duration(cfg.PiecerTimeoutMin) * time.Minute
	// The nudge verb waits at most half the piecer's time for the reply, so the piecer keeps the rest to act on what it read.
	nudgeWait := min(timeout/2, piecerNudgeWaitCeiling)
	if keepWarm := seams.KeepWarmCap(engine); keepWarm > 0 {
		nudgeWait = min(nudgeWait, keepWarm)
	}
	names := make([]string, len(verbs))
	items := make([]string, len(verbs))
	for i, verb := range verbs {
		names[i] = verb.name
		items[i] = fmt.Sprintf("- `%s`: %s", verb.name, fmt.Sprintf(verb.how, stop.child.PairDir, stop.slug, nudgeWait))
	}
	prompt, err := PiecerPrompt(d.deps.StencilsDir, engine, PiecerPromptInput{
		Slug: stop.slug, PairDir: stop.child.PairDir, Class: piecerClassWords(stop.class), Line: stop.line,
		Verbs: strings.Join(items, "\n"), VerbNames: quotedNames(append(names, piecerVerbNone)),
		VerdictPath: verdictPath, Parent: orch,
	})
	if err != nil {
		return err
	}
	guid, strand, err := seams.Shuttle.StartNamed(PiecerSpec(prompt, verdictPath, engine, choice, timeout))
	if err != nil {
		return fmt.Errorf("start the piecer: %w", err)
	}
	piecer := PiecerState{
		Slug: stop.slug, Key: stop.key, Class: stop.class, Line: stop.line, Place: placeOf(stop.child), Verbs: names,
		StrandGUID: guid, Strand: strand, Dir: dir, Deadline: now.Add(timeout),
	}
	err = UpdateState(d.geom.StatePath, func(s *State) error {
		s.Piecers = append(s.Piecers, piecer)
		return nil
	})
	if err != nil {
		d.stopPiecerStrand(guid)
		return err
	}
	logger.Info("dobbyengine: a piecer started", "worktree", d.geom.WorktreeName, "slug", stop.slug, "key", stop.key, "strand", guid)
	d.logLine(now, fmt.Sprintf("piecer started for %s %s %s", stop.slug, stop.class, stop.key))
	return nil
}

// unsafePathChar matches a character a stop key may hold that an attempt directory's name does not.
var unsafePathChar = regexp.MustCompile(`[^A-Za-z0-9-]`)

// pathSafe returns key with every character that is not a letter, a digit or a dash replaced by a dash.
func pathSafe(key string) string {
	return unsafePathChar.ReplaceAllString(key, "-")
}

// quotedNames renders names as backticked names joined by commas.
func quotedNames(names []string) string {
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = "`" + name + "`"
	}
	return strings.Join(quoted, ", ")
}

// piecerClassWords words the event class of a stop for the piecer's prompt.
func piecerClassWords(class string) string {
	if class == hubevents.ClassChase {
		return "a chase of a stall nothing settled"
	}
	return "a run notice"
}

// piecerStep settles every piecer in flight, and keeps the loop out of its idle backoff while one runs.
// A failure is logged once per episode and never fails the tick.
func (d *daemon) piecerStep(ctx context.Context, now time.Time) {
	if d.deps.Piecer.Shuttle == nil {
		return
	}
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		d.piecerFailures.Fail("state", "dobbyengine: the state record is unreadable; no piecer is settled this tick", "error", err)
		return
	}
	d.piecerFailures.Recover("state", "dobbyengine: the state record reads again for the piecer")
	for _, piecer := range current.Piecers {
		d.busy = true
		d.settlePiecer(ctx, now, piecer)
	}
}

// settlePiecer ends piecer once its verdict is written or its deadline has passed.
// The deadline moves out by the time the piecer waited at usage limits.
// A settled verdict records the piecer's call once the piecer is removed from the state record.
// An escalate hands the stop on at once.
// A verdict that does not read may be caught mid-write, so it hands the stop on only once the deadline has passed.
// A piecer owing the orch a line retries the send on probe ticks only.
func (d *daemon) settlePiecer(ctx context.Context, now time.Time, piecer PiecerState) {
	if piecer.OwedLine != "" {
		if d.probeDue {
			d.sendOwedLine(ctx, piecer)
		}
		return
	}
	verdict, written, err := readPiecerVerdict(filepath.Join(piecer.Dir, piecerVerdictFile), piecer.Verbs)
	switch {
	case written && err == nil && verdict.Verdict == piecerSettled:
		d.stopPiecerStrand(piecer.StrandGUID)
		if d.dropPiecer(piecer) != nil {
			return
		}
		d.recordPiecerSettle(ctx, piecer, verdict)
		d.logLine(now, fmt.Sprintf("piecer settled %s %s with %s: %s", piecer.Slug, piecer.Key, verdict.Verb, oneLine(verdict.Why)))
	case written && err == nil:
		d.stopPiecerStrand(piecer.StrandGUID)
		d.handOnPiecerStop(ctx, now, piecer, "the piecer escalated: "+verdict.Question)
	case now.Before(d.agentDeadline(d.deps.Piecer.Shuttle, piecer.StrandGUID, piecer.Deadline, now)):
	case written:
		d.stopPiecerStrand(piecer.StrandGUID)
		d.handOnPiecerStop(ctx, now, piecer, "the piecer's verdict does not read: "+err.Error())
	default:
		d.stopPiecerStrand(piecer.StrandGUID)
		d.handOnPiecerStop(ctx, now, piecer, "the piecer wrote no verdict by its deadline")
	}
}

// readPiecerVerdict reads the verdict at path and reports whether it is written.
// It refuses a verdict other than settled or escalate, and an escalate with no question.
// It refuses a settled verdict with no why, or with a verb that is neither in verbs nor none.
func readPiecerVerdict(path string, verbs []string) (PiecerVerdict, bool, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return PiecerVerdict{}, false, nil
	}
	if err != nil {
		return PiecerVerdict{}, true, err
	}
	verdict, err := parsePiecerVerdict(raw)
	if err != nil {
		return PiecerVerdict{}, true, err
	}
	switch verdict.Verdict {
	case piecerSettled:
		if strings.TrimSpace(verdict.Why) == "" {
			return verdict, true, errors.New("a settled verdict names no why")
		}
		if verdict.Verb != piecerVerbNone && !slices.Contains(verbs, verdict.Verb) {
			return verdict, true, fmt.Errorf("a settled verdict names the verb %q, which is none of %s", verdict.Verb, quotedNames(append(slices.Clone(verbs), piecerVerbNone)))
		}
	case piecerEscalate:
		if strings.TrimSpace(verdict.Question) == "" {
			return verdict, true, errors.New("an escalate verdict names no question for the orch")
		}
	default:
		return verdict, true, fmt.Errorf("the verdict %q is neither %s nor %s", verdict.Verdict, piecerSettled, piecerEscalate)
	}
	return verdict, true, nil
}

// parsePiecerVerdict parses raw, a piecer's verdict file, as YAML.
// A piecer writes its free text unquoted, where a colon followed by a space or a leading quote breaks the YAML,
// so a verdict that is no YAML is read line by line instead:
// the first line that opens with one of the verdict's keys and a colon sets that field to the rest of the line,
// and any other non-blank line continues the field above it.
// The verdict and the verb, being single words, are still decoded as YAML, so quotes and a comment drop off them;
// the free text is kept as written.
// It returns the YAML error when no line opens with a key.
func parsePiecerVerdict(raw []byte) (PiecerVerdict, error) {
	var parsed PiecerVerdict
	yamlErr := yaml.Unmarshal(raw, &parsed)
	if yamlErr == nil {
		return parsed, nil
	}
	var verdict PiecerVerdict
	fields := map[string]*string{
		"verdict": &verdict.Verdict, "verb": &verdict.Verb, "why": &verdict.Why, "question": &verdict.Question,
	}
	var current *string
	seen := map[string]bool{}
	for line := range strings.Lines(string(raw)) {
		key, value, found := strings.Cut(line, ":")
		if field, known := fields[key]; found && known && !seen[key] {
			seen[key] = true
			current = field
			*field = strings.TrimSpace(value)
			var decoded string
			if (key == "verdict" || key == "verb") && yaml.Unmarshal([]byte(*field), &decoded) == nil {
				*field = decoded
			}
			continue
		}
		if current != nil && strings.TrimSpace(line) != "" {
			*current = strings.TrimSpace(*current + " " + strings.TrimSpace(line))
		}
	}
	if current == nil {
		return PiecerVerdict{}, yamlErr
	}
	return verdict, nil
}

// recordPiecerSettle records the piecer's call as a lym-settle event with the piecer as actor.
// The event goes to the batched report when the dobby's beam.orch_wake_batched lists lym-settle at the run's level.
// Otherwise, or when the batched append fails, a line names the call to the orch at once.
// The event then records a wake when that line was sent.
// It stays batched when the line was not sent, so the next report lists the call.
func (d *daemon) recordPiecerSettle(ctx context.Context, piecer PiecerState, verdict PiecerVerdict) {
	what := fmt.Sprintf("the piecer settled the %s %s with %s", piecer.Class, piecer.Key, verdict.Verb)
	draft := hubevents.Draft{
		Actor: agentname.RolePiecer, Entry: hubevents.Entry{Slug: piecer.Slug}, Kind: hubevents.KindSettle,
		What: what, Why: verdict.Why, Class: hubevents.ClassLymSettle, Beam: d.geom.WorktreeName,
	}
	if d.deps.RecordEvents != nil && d.deliversBatched(piecer.Slug, hubevents.ClassLymSettle) {
		batched := draft
		batched.Delivery = hubevents.DeliveryBatched
		if d.deps.RecordEvents(batched) == nil {
			return
		}
	}
	line := fmt.Sprintf("%s %s: %s: %s", piecerLinePrefix, piecer.Slug, what, oneLine(verdict.Why))
	draft.Delivery = hubevents.DeliveryWake
	if err := d.sendPiecerLine(ctx, piecer, line); err != nil {
		logger.Warn("dobbyengine: the line of a stop a piecer settled did not reach the orch", "slug", piecer.Slug, "key", piecer.Key, "error", err)
		draft.Delivery = hubevents.DeliveryBatched
	}
	if d.deps.RecordEvents != nil {
		_ = d.deps.RecordEvents(draft)
	}
}

// handOnPiecerStop sends the stop of piecer on to the orch with reason, or drops it when its run has moved on.
// The line is stored in the piecer's record before it is sent, so a send that fails is tried again on the next tick.
// A chased stall's chase counts from the hand-on, so its knock-off post comes one chase interval after the orch got it.
func (d *daemon) handOnPiecerStop(ctx context.Context, now time.Time, piecer PiecerState, reason string) {
	if moved, read := d.stopMovedOn(piecer.Slug, piecer.Place); read && moved {
		_ = d.dropPiecer(piecer)
		d.logLine(now, fmt.Sprintf("dropped the stale stop %s of %s after its piecer: its run has moved on", piecer.Key, piecer.Slug))
		return
	}
	piecer.OwedLine = piecer.Line + "; " + oneLine(reason)
	err := UpdateState(d.geom.StatePath, func(s *State) error {
		for i := range s.Piecers {
			if s.Piecers[i].Slug == piecer.Slug && s.Piecers[i].Key == piecer.Key {
				s.Piecers[i].OwedLine = piecer.OwedLine
			}
		}
		if piecer.Class != hubevents.ClassChase {
			return nil
		}
		run := s.Runs[piecer.Slug]
		for i := range run.KnockOff.Stalls {
			if run.KnockOff.Stalls[i].Key == piecer.Key {
				run.KnockOff.Stalls[i].ChasedAt = now
			}
		}
		if s.Runs != nil {
			s.Runs[piecer.Slug] = run
		}
		return nil
	})
	if err != nil {
		d.piecerFailures.Fail("record", "dobbyengine: a piecer's hand-on could not be recorded; the next tick tries again", "slug", piecer.Slug, "error", err)
		return
	}
	d.piecerFailures.Recover("record", "dobbyengine: piecer hand-ons are recorded again", "slug", piecer.Slug)
	d.logLine(now, fmt.Sprintf("piecer handed %s %s on to the orch: %s", piecer.Slug, piecer.Key, oneLine(reason)))
	d.sendOwedLine(ctx, piecer)
}

// sendOwedLine sends the line piecer owes the orch, records its event as a wake and drops the piecer.
// A send that fails is tried again on the next probe tick, and only a failure on a probe tick counts as an attempt,
// so the piecerPostAttempts bound spans probe ticks rather than the fast scheduling ticks.
// The line is dropped once the attempts are spent.
func (d *daemon) sendOwedLine(ctx context.Context, piecer PiecerState) {
	err := d.sendPiecerLine(ctx, piecer, piecer.OwedLine)
	if err == nil {
		kind := hubevents.KindRunNotice
		if piecer.Class == hubevents.ClassChase {
			kind = hubevents.KindChase
		}
		_ = d.recordRunEvent(kind, piecer.Slug, eventText(piecer.OwedLine), piecer.Class, hubevents.DeliveryWake)
		_ = d.dropPiecer(piecer)
		return
	}
	if !d.probeDue {
		logger.Warn("dobbyengine: a stop a piecer handed on did not reach the orch; the next probe tick tries again", "slug", piecer.Slug, "key", piecer.Key, "error", err)
		return
	}
	piecer.Attempts++
	logger.Warn("dobbyengine: a stop a piecer handed on did not reach the orch", "slug", piecer.Slug, "key", piecer.Key, "attempt", piecer.Attempts, "error", err)
	if piecer.Attempts >= piecerPostAttempts {
		logger.Warn("dobbyengine: a stop a piecer handed on is dropped", "slug", piecer.Slug, "key", piecer.Key, "attempts", piecer.Attempts)
		_ = d.dropPiecer(piecer)
		return
	}
	updateErr := UpdateState(d.geom.StatePath, func(s *State) error {
		for i := range s.Piecers {
			if s.Piecers[i].Slug == piecer.Slug && s.Piecers[i].Key == piecer.Key {
				s.Piecers[i].Attempts = piecer.Attempts
			}
		}
		return nil
	})
	if updateErr != nil {
		logger.Warn("dobbyengine: a piecer's post attempts could not be recorded", "slug", piecer.Slug, "error", updateErr)
	}
}

// sendPiecerLine sends line about the stop of piecer to the orch, by the seam its class's lines go through.
func (d *daemon) sendPiecerLine(ctx context.Context, piecer PiecerState, line string) error {
	if piecer.Class == hubevents.ClassChase {
		if d.deps.KnockOff.Orch == nil {
			return ErrNoOrchStrand
		}
		return d.deps.KnockOff.Orch(ctx, piecer.Slug, line)
	}
	if d.deps.RunNotices.Post == nil {
		return ErrNoOrchStrand
	}
	return d.deps.RunNotices.Post(ctx, piecer.Slug, line)
}

// piecerInFlight reports whether a piecer works on the stop key of slug, or has yet to hand it on.
// A state record that does not read counts as none.
func (d *daemon) piecerInFlight(slug, key string) bool {
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(current.Piecers, func(p PiecerState) bool { return p.Slug == slug && p.Key == key })
}

// PiecerRun returns the run whose stop the piecer named strand works on, read from the state record at path.
// It lets a verb the piecer runs act on that run alone, whatever run the piecer names.
// The latest entry carrying the name decides, since an ended piecer's entry can outlive its strand.
// found is false when no entry carries the name.
// It is also false when the latest one's piecer has handed its stop on to the orch, and so is no longer at work.
// An absent record finds nothing.
func PiecerRun(path, strand string) (slug string, found bool, err error) {
	current, _, err := ReadState(path)
	if err != nil {
		return "", false, err
	}
	for _, piecer := range slices.Backward(current.Piecers) {
		if piecer.Strand != strand {
			continue
		}
		if piecer.OwedLine != "" {
			break
		}
		return piecer.Slug, true, nil
	}
	return "", false, nil
}

// dropPiecer removes piecer from the state record and returns the error of a failed write, after logging it as a Warn.
// The next tick settles the piecer again.
func (d *daemon) dropPiecer(piecer PiecerState) error {
	err := UpdateState(d.geom.StatePath, func(s *State) error {
		s.Piecers = slices.DeleteFunc(s.Piecers, func(p PiecerState) bool { return p.Slug == piecer.Slug && p.Key == piecer.Key })
		return nil
	})
	if err != nil {
		logger.Warn("dobbyengine: a piecer could not be dropped from the state record", "slug", piecer.Slug, "key", piecer.Key, "error", err)
	}
	return err
}

// stopPiecerStrand ends a piecer's strand; a failure is logged, since the piecer ends on its own at its timeout.
func (d *daemon) stopPiecerStrand(guid string) {
	if err := d.deps.Piecer.Shuttle.StopStrand(guid); err != nil {
		logger.Warn("dobbyengine: a piecer's strand did not stop", "worktree", d.geom.WorktreeName, "strand", guid, "error", err)
	}
}
