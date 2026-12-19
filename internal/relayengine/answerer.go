// answerer.go starts the relay's answerer, a cold agent that answers a run agent's question within the run's records.
// It also settles the answerers in flight.
// It relays an answer to the asker, has lym record a decision or hands the question on to the orch.

package relayengine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/editdirective"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/parentdirective"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// AnswererRole is the agent-name role of an answerer's strand.
const AnswererRole = agentname.RoleAnswerer

const (
	// answererStencilName is the registered name of the answerer's opening stencil.
	answererStencilName = "autonomy-answerer"
	// answererReplyStencilName is the instruction a relayed answer of the answerer opens with.
	answererReplyStencilName = "autonomy-reply-answerer"
	// handOnStencilName is the note a forward file carries over the answerer's reason for handing a question on.
	handOnStencilName = "autonomy-hand-on"
	// answererVerdictFile is the file in an answerer's directory that the answerer writes its verdict to.
	answererVerdictFile = "verdict.yaml"
	// answererLabel names the answerer as the sender of the text the relay quotes from it.
	answererLabel = "the answerer"
)

// The verdicts an answerer writes.
const (
	// answererAnswer is a question the run's records answer.
	answererAnswer = "answer"
	// answererDecide is a decision the run's records settle, which lym records and answers the asker with.
	answererDecide = "decide"
	// answererEscalate is a question the answerer hands on to the orch with its reason.
	answererEscalate = "escalate"
)

// AnswererDeps are the seams of the answerer, which the hub wiring gives to every relay.
// A nil Shuttle, Resolve, LoadConfig or Run starts no answerer, and every question goes to the orch as before.
type AnswererDeps struct {
	// Shuttle starts and stops the answerers.
	Shuttle dobbyengine.AgentShuttle
	// Resolve resolves beam.answerer's model-spec to the model choice an answerer launches with.
	Resolve func(spec string) (shuttleengine.ModelChoice, error)
	// LoadConfig reads the dobby's own beam.yaml, whose beam.answerer and beam.answerer_timeout_min an answerer starts on.
	LoadConfig func() (dobbyengine.Config, error)
	// Run reads where the records of the run slug live.
	Run func(slug string) (AnswererRun, error)
}

// AnswererRun is where the records of the run whose question an answerer answers live.
type AnswererRun struct {
	// WorktreeDir is the run's task worktree, whose repository the answerer reads.
	WorktreeDir string
	// DecisionRecordPath is the run's decision record.
	DecisionRecordPath string
	// PlanDir is the directory of the run's plan.
	PlanDir string
}

// AnswererPromptInput carries what the answerer stencil's markers are filled from.
type AnswererPromptInput struct {
	// Slug is the run whose agent asked the question.
	Slug string
	// Run is where the run's records live.
	Run AnswererRun
	// Question is the agent's question, quoted as data under a line naming its asker.
	Question string
	// VerdictPath is the one file the answerer writes.
	VerdictPath string
	// Parent is the name of the orch the question would otherwise go to, empty when there is none.
	Parent string
}

// AnswererPrompt composes an answerer's launch prompt for the engine named engine.
// It reads the answerer stencil from stencilsDir at call time and fills its markers from in.
// The hand-back parent directive names in.Parent, since the verdict file is the answerer's channel to the orch.
// A stencil read or fill error is returned wrapped with the stencil's name.
func AnswererPrompt(stencilsDir, engine string, in AnswererPromptInput) (string, error) {
	directive, err := parentdirective.HandBack(stencilsDir, in.Parent)
	if err != nil {
		return "", err
	}
	editDirective, err := editdirective.Directive(stencilsDir, engine)
	if err != nil {
		return "", err
	}
	template, err := stencilstore.Read(stencilsDir, answererStencilName)
	if err != nil {
		return "", fmt.Errorf("autonomy: answerer prompt: read stencil %q: %w", answererStencilName, err)
	}
	filled, err := stencil.Fill(template, map[string]string{
		"slug":                     in.Slug,
		"worktree_dir":             in.Run.WorktreeDir,
		"decision_record":          in.Run.DecisionRecordPath,
		"plan_dir":                 in.Run.PlanDir,
		"question":                 strings.TrimSpace(in.Question),
		"verdict_path":             in.VerdictPath,
		parentdirective.MarkerName: directive,
		editdirective.MarkerName:   editDirective,
	})
	if err != nil {
		return "", fmt.Errorf("autonomy: answerer prompt: fill stencil %q: %w", answererStencilName, err)
	}
	return string(filled), nil
}

// AnswererSpec composes the shuttle spec an answerer launches from.
// PromptEngine is engine, the engine the prompt was rendered for, which must be the one model resolves to.
// OutputFiles holds verdictPath alone, and ConfigRole is the answerer role, whose skills come from agents.yaml.
// The launch is read-only.
// Its guard refuses every lym verb but the reads, every git write and every write but the verdict.
func AnswererSpec(prompt, verdictPath, engine string, model shuttleengine.ModelChoice, timeout time.Duration) shuttleengine.Spec {
	return shuttleengine.Spec{
		Prompt:       prompt,
		PromptEngine: engine,
		ConfigRole:   agentconfig.RoleAnswerer,
		OutputFiles:  []string{verdictPath},
		ModelChoice:  model,
		Timeout:      timeout,
		Role:         AnswererRole,
		Segment:      segmentcolor.Coordinator,
		ReadOnly:     true,
	}
}

// answererEntry is what the relay record keeps of one answerer in flight, keyed by its question's id.
type answererEntry struct {
	// OriginalID is the id of the question the relay holds.
	OriginalID int64 `json:"original_id"`
	// TakenOver reports a question held under the old autonomy module's name, which the relay answers under that name.
	TakenOver bool `json:"taken_over,omitempty"`
	// Asker is the strand that asked the question.
	Asker string `json:"asker"`
	// Run is the slug of the run the question concerns.
	Run string `json:"run"`
	// Question is the question's text.
	Question string `json:"question"`
	// Topic is the question's creel topic.
	Topic string `json:"topic,omitempty"`
	// Orch is the orch the question goes to when the answerer hands it on.
	Orch string `json:"orch"`
	// StrandGUID is the answerer's strand.
	StrandGUID string `json:"strand_guid,omitempty"`
	// Dir is the answerer's directory, which holds its verdict.
	Dir string `json:"dir"`
	// Deadline is when the answerer is due to have written its verdict, before its waits at a usage limit move it.
	Deadline time.Time `json:"deadline"`
	// HandOn is the reason the question goes on to the orch once the answerer ended without an answer the relay relays.
	// It is empty while the answerer works.
	HandOn string `json:"hand_on,omitempty"`
	// Recorded reports that lym recorded the answerer's decision, so a retried settle only answers the asker.
	Recorded bool `json:"recorded,omitempty"`
	// Held is the newest held-turn notice of the asker batched while the answerer works, nil while none is.
	Held *batchedNotice `json:"held,omitempty"`
}

// answererVerdict is what an answerer writes to its verdict file.
type answererVerdict struct {
	// Verdict is answer, decide or escalate.
	Verdict string `yaml:"verdict"`
	// Answer is what an answer verdict tells the asker.
	Answer string `yaml:"answer"`
	// Title, Decision and Rationale are the entry a decide verdict has lym record.
	Title     string `yaml:"title"`
	Decision  string `yaml:"decision"`
	Rationale string `yaml:"rationale"`
	// RestsOn names the lines of the entry or the record a decide verdict's decision follows from.
	RestsOn string `yaml:"rests_on"`
	// Reason is why an escalate verdict hands the question on.
	Reason string `yaml:"reason"`
	// OperatorStep is the command only the operator can run that an escalated question asks for, empty for none.
	OperatorStep string `yaml:"operator_step"`
}

// verdictListSeparator joins the items of a list an answerer gave for a text key.
const verdictListSeparator = "; "

// UnmarshalYAML implements yaml.Unmarshaler.
// A key whose value is a list reads as one string, its items joined by verdictListSeparator.
// An answerer agent may list the lines a decision rests on where the verdict takes one string.
func (v *answererVerdict) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.MappingNode {
		for i := 1; i < len(node.Content); i += 2 {
			joinSequence(node.Content[i])
		}
	}
	type plainVerdict answererVerdict
	return node.Decode((*plainVerdict)(v))
}

// joinSequence turns node, when it is a list, into one string scalar of its items, each rendered as text.
// An unquoted item holding a colon and a space parses as a mapping, so an item that is no scalar renders as its YAML.
// An alias item reads as what it refers to.
// Any other node, and a list with an item that does not render, is left as it is.
func joinSequence(node *yaml.Node) {
	if node.Kind != yaml.SequenceNode {
		return
	}
	items := make([]string, 0, len(node.Content))
	for _, item := range node.Content {
		if item.Kind == yaml.AliasNode {
			item = item.Alias
		}
		text := item.Value
		if item.Kind != yaml.ScalarNode {
			rendered, err := yaml.Marshal(item)
			if err != nil {
				return
			}
			text = string(rendered)
		}
		items = append(items, strings.TrimSpace(text))
	}
	*node = yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: strings.Join(items, verdictListSeparator), Line: node.Line, Column: node.Column}
}

// offerAnswerer starts an answerer on the question item, at every autonomy level.
// orch is the orch the question goes to when the answerer hands it on.
// It reports whether an answerer took the question, so the caller forwards nothing.
// A question no answerer may settle reports false, so it goes straight to the orch.
// A failure to start reports false, so the question goes to the orch as before, and is logged once per episode.
// A question an answerer already works on reports true and starts no second one.
func (m *Relay) offerAnswerer(now time.Time, item Item, orch string) bool {
	seams := m.deps.Answerer
	if seams.Shuttle == nil || seams.Resolve == nil || seams.LoadConfig == nil || seams.Run == nil || item.Slug == "" {
		return false
	}
	record, err := m.readRecord()
	if err != nil {
		return false
	}
	if _, answering := record.Answerers[item.ID]; answering {
		return true
	}
	if !answererMaySettle(item.Sender) {
		return false
	}
	return m.noteStep("start an answerer", m.startAnswerer(now, item, orch)) == nil
}

// answererMaySettle reports whether an answerer may settle a question asked by sender.
// A raddle agent's question goes to the orch whatever it asks:
// its main asks, the split's approval or change and an amendment of the Sketch's record, are the orch's alone.
func answererMaySettle(sender string) bool {
	name, err := agentname.Parse(sender)
	return err != nil || !agentname.MatchesRole(name.Role, agentname.RoleRaddle)
}

// startAnswerer launches an answerer on the question item and records it in the relay record.
// It reads beam.answerer and beam.answerer_timeout_min from the dobby's own beam.yaml at each start,
// so a change of model takes effect on the next question.
// A record that cannot be written ends the answerer again, so no unrecorded answerer is left running.
func (m *Relay) startAnswerer(now time.Time, item Item, orch string) error {
	seams := m.deps.Answerer
	cfg, err := seams.LoadConfig()
	if err != nil {
		return fmt.Errorf("load beam.yaml for the answerer's model: %w", err)
	}
	choice, err := seams.Resolve(cfg.Answerer)
	if err != nil {
		return fmt.Errorf("resolve the answerer's model %q: %w", cfg.Answerer, err)
	}
	engine, err := seams.Shuttle.EngineName(choice)
	if err != nil {
		return fmt.Errorf("resolve the answerer's engine: %w", err)
	}
	run, err := seams.Run(item.Slug)
	if err != nil {
		return fmt.Errorf("locate the records of run %s: %w", item.Slug, err)
	}
	dir := filepath.Join(m.deps.Paths.AnswerersDir, strconv.FormatInt(item.ID, 10))
	// A directory left by an earlier answerer on the same question holds its verdict.
	// This answerer must not be read as that one.
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	verdictPath := filepath.Join(dir, answererVerdictFile)
	prompt, err := AnswererPrompt(m.deps.StencilsDir, engine, AnswererPromptInput{
		Slug: item.Slug, Run: run, Question: quote(item.Sender, item.Line), VerdictPath: verdictPath, Parent: orch,
	})
	if err != nil {
		return err
	}
	timeout := time.Duration(cfg.AnswererTimeoutMin) * time.Minute
	guid, err := seams.Shuttle.Start(AnswererSpec(prompt, verdictPath, engine, choice, timeout))
	if err != nil {
		return fmt.Errorf("start the answerer: %w", shuttleengine.ModelKey{Module: "beam", Key: "answerer"}.Wrap(err))
	}
	entry := answererEntry{
		OriginalID: item.ID, TakenOver: item.takenOver, Asker: item.Sender, Run: item.Slug, Question: item.Line, Topic: item.Tags.Topic,
		Orch: orch, StrandGUID: guid, Dir: dir, Deadline: now.Add(timeout),
	}
	if err := m.putAnswerer(entry); err != nil {
		m.stopAnswerer(entry)
		return err
	}
	m.record(item.Slug, fmt.Sprintf("started an answerer for question #%d from %s", item.ID, item.Sender),
		"an answerer reads the run's records before its question reaches the orch")
	return nil
}

// settleAnswerers settles every answerer in flight at now.
// Each answerer's failure is joined into the error and leaves its entry for the next tick.
// A relay with no shuttle leaves every entry for one that has it.
func (m *Relay) settleAnswerers(ctx context.Context, now time.Time) error {
	if m.deps.Answerer.Shuttle == nil {
		return nil
	}
	record, err := m.readRecord()
	if err != nil {
		return err
	}
	if len(record.Answerers) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(record.Answerers))
	for id := range record.Answerers {
		ids = append(ids, id)
	}
	slices.Sort(ids)

	var runs []string
	runsKnown := false
	if m.deps.Runs != nil {
		runs, runsKnown = m.deps.Runs()
	}
	var failures []error
	for _, id := range ids {
		if err := m.settleAnswerer(ctx, now, record.Answerers[id], runs, runsKnown); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// settleAnswerer ends entry's answerer once its verdict is written or its deadline has passed.
// The deadline moves out by the time the answerer waited at usage limits.
// An answer is relayed to the asker.
// A decide has lym record the decision, then answers the asker with it.
// An escalate hands the question on at once.
// One naming a step only the operator can take also files that step's user note.
// A verdict that does not read may be caught mid-write, so it hands the question on only once the deadline has passed.
// A question settled, moved to the orch or gone, or whose run left this dobby, ends its answerer with no hand-on.
func (m *Relay) settleAnswerer(ctx context.Context, now time.Time, entry answererEntry, runs []string, runsKnown bool) error {
	standing, err := m.originalStateOf(entry.OriginalID)
	if err != nil {
		return err
	}
	if standing != originalHeld {
		m.stopAnswerer(entry)
		m.record(entry.Run, fmt.Sprintf("dropped the answerer of question #%d", entry.OriginalID), "the question is settled, moved to the orch or gone")
		return m.removeAnswerer(entry.OriginalID)
	}
	if entry.Run != "" && runsKnown && !slices.Contains(runs, entry.Run) {
		m.stopAnswerer(entry)
		if err := m.holder(entry.TakenOver).SettleUnanswered(entry.OriginalID); err != nil {
			return fmt.Errorf("settle question #%d unanswered: %w", entry.OriginalID, err)
		}
		m.record(entry.Run, fmt.Sprintf("settled question #%d unanswered", entry.OriginalID), "its run is no longer under this dobby")
		return m.removeAnswerer(entry.OriginalID)
	}
	if entry.HandOn != "" {
		return m.handOnQuestion(ctx, entry)
	}

	verdict, written, err := readAnswererVerdict(filepath.Join(entry.Dir, answererVerdictFile))
	switch {
	case written && err == nil && verdict.Verdict == answererAnswer:
		m.stopAnswerer(entry)
		return m.relayAnswer(ctx, now, entry, verdict.Answer)
	case written && err == nil && verdict.Verdict == answererDecide:
		m.stopAnswerer(entry)
		return m.recordDecision(ctx, now, entry, verdict)
	case written && err == nil:
		m.stopAnswerer(entry)
		if err := m.takeUpStep(ctx, entry, verdict.OperatorStep); err != nil {
			return err
		}
		return m.startHandOn(ctx, entry, "the answerer escalated: "+verdict.Reason)
	case now.Before(m.answererDeadline(entry, now)):
		return nil
	case written:
		m.stopAnswerer(entry)
		return m.startHandOn(ctx, entry, "the answerer's verdict does not read: "+err.Error())
	default:
		m.stopAnswerer(entry)
		return m.startHandOn(ctx, entry, "the answerer wrote no verdict by its deadline")
	}
}

// readAnswererVerdict reads the verdict at path and reports whether it is written.
// It refuses a verdict other than answer, decide or escalate, an answer with no answer and an escalate with no reason.
// It refuses a decide that lacks its title, decision, rationale or the lines it rests on.
func readAnswererVerdict(path string) (answererVerdict, bool, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return answererVerdict{}, false, nil
	}
	if err != nil {
		return answererVerdict{}, true, err
	}
	var verdict answererVerdict
	if err := yaml.Unmarshal(raw, &verdict); err != nil {
		return answererVerdict{}, true, err
	}
	switch verdict.Verdict {
	case answererAnswer:
		if strings.TrimSpace(verdict.Answer) == "" {
			return verdict, true, errors.New("an answer verdict names no answer")
		}
	case answererDecide:
		for _, field := range []struct{ key, value string }{
			{"title", verdict.Title}, {"decision", verdict.Decision}, {"rationale", verdict.Rationale}, {"rests_on", verdict.RestsOn},
		} {
			if strings.TrimSpace(field.value) == "" {
				return verdict, true, fmt.Errorf("a decide verdict names no %s", field.key)
			}
		}
	case answererEscalate:
		if strings.TrimSpace(verdict.Reason) == "" {
			return verdict, true, errors.New("an escalate verdict names no reason")
		}
	default:
		return verdict, true, fmt.Errorf("the verdict %q is none of %s, %s and %s", verdict.Verdict, answererAnswer, answererDecide, answererEscalate)
	}
	return verdict, true, nil
}

// answererDeadline returns entry's deadline moved later by every wait at a usage limit its answerer recorded up to now.
// A wait that cannot be read counts as none.
func (m *Relay) answererDeadline(entry answererEntry, now time.Time) time.Time {
	waited, err := m.deps.Answerer.Shuttle.UsageLimitWaitWithin(entry.StrandGUID, time.Time{}, now)
	if err != nil {
		logger.Info("relayengine: an answerer's usage-limit wait is unreadable; its deadline stands", "strand", entry.StrandGUID, "error", err)
		return entry.Deadline
	}
	return entry.Deadline.Add(waited)
}

// relayAnswer answers entry's question with answer, signed as the question's holder, at now, and removes the entry.
// The reply opens with the instruction naming the answer as the answerer's reading of the run's records.
// Under it comes the answer, quoted as data.
// A reply creel refuses hands the question on to the orch with the answer, since a refusal repeats on every retry.
// A relayed answer starts the asker's wait and drops the held-turn notice batched while the answerer worked.
func (m *Relay) relayAnswer(ctx context.Context, now time.Time, entry answererEntry, answer string) error {
	instruction, err := stencilstore.Read(m.deps.StencilsDir, answererReplyStencilName)
	if err != nil {
		return fmt.Errorf("read the answerer's reply instruction: %w", err)
	}
	text := strings.TrimSpace(stencil.StripLeadingComment(string(instruction))) + "\n\n" + quote(answererLabel, answer)
	if _, err := m.holder(entry.TakenOver).Reply(entry.OriginalID, text); err != nil {
		if !creelengine.IsDaemonRefusal(err) {
			return fmt.Errorf("reply to #%d for %s: %w", entry.OriginalID, entry.Asker, err)
		}
		logger.Warn("relayengine: creel refused the relay of the answerer's answer, so the question is handed on", "original", entry.OriginalID, "error", err)
		return m.startHandOn(ctx, entry, fmt.Sprintf("creel refused the relay of the answerer's answer (%v), which was: %s", err, answer))
	}
	m.record(entry.Run, fmt.Sprintf("relayed the answerer's answer to question #%d to %s", entry.OriginalID, entry.Asker),
		"the answerer answered within the run's records")
	m.startWait(entry.Asker, entry.Run, now)
	return m.removeAnswerer(entry.OriginalID)
}

// startHandOn records reason as the hand-on of entry's question and sends the question on to the orch.
// The reason is stored before the send, so a send that fails is tried again on the next tick.
func (m *Relay) startHandOn(ctx context.Context, entry answererEntry, reason string) error {
	entry.HandOn = reason
	if err := m.putAnswerer(entry); err != nil {
		return err
	}
	return m.handOnQuestion(ctx, entry)
}

// handOnQuestion sends entry's question to the orch with its hand-on reason, as the relay forwards any question.
// Recording the forward drops the entry in the same write, so the question goes out once.
// A held-turn notice of the asker batched while the answerer worked goes to the orch first, as a run post.
// The entry drops the notice once it is mailed,
// so a hand-on retried after a failed question send does not mail it again.
func (m *Relay) handOnQuestion(ctx context.Context, entry answererEntry) error {
	orch := entry.Orch
	if orch == "" {
		strand, recorded := m.deps.Orch()
		if !recorded {
			return fmt.Errorf("hand question #%d on: %w", entry.OriginalID, dobbyengine.ErrNoOrchStrand)
		}
		orch = strand
	}
	if entry.Held != nil {
		if err := m.mailBatched(ctx, entry.Run, *entry.Held); err != nil {
			return err
		}
		entry.Held = nil
		if err := m.putAnswerer(entry); err != nil {
			return err
		}
	}
	item := Item{
		Kind:      KindQuestion,
		Slug:      entry.Run,
		Line:      entry.Question,
		Sender:    entry.Asker,
		ID:        entry.OriginalID,
		Tags:      creelengine.PostTags{Run: entry.Run, Topic: entry.Topic},
		HandOn:    entry.HandOn,
		takenOver: entry.TakenOver,
	}
	if err := m.dispatch(ctx, item, orch); err != nil {
		return err
	}
	m.record(entry.Run, fmt.Sprintf("handed question #%d on to %s", entry.OriginalID, orch), entry.HandOn)
	return nil
}

// stopAnswerer ends entry's answerer strand; a failure is logged, since the answerer ends on its own at its timeout.
func (m *Relay) stopAnswerer(entry answererEntry) {
	if entry.StrandGUID == "" {
		return
	}
	if err := m.deps.Answerer.Shuttle.StopStrand(entry.StrandGUID); err != nil {
		logger.Warn("relayengine: an answerer's strand did not stop", "strand", entry.StrandGUID, "error", err)
	}
}

// putAnswerer records entry under its question's id.
func (m *Relay) putAnswerer(entry answererEntry) error {
	return m.updateRecord(func(record *relayRecord) {
		if record.Answerers == nil {
			record.Answerers = map[int64]answererEntry{}
		}
		record.Answerers[entry.OriginalID] = entry
	})
}

// removeAnswerer drops the entry of the question originalID.
func (m *Relay) removeAnswerer(originalID int64) error {
	return m.updateRecord(func(record *relayRecord) { delete(record.Answerers, originalID) })
}
