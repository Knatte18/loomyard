// relayer.go declares the run relay, its creel and environment seams, and its dispatch of one item to the orch.

package relayengine

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// Creel is the creel calls the relay makes as one program.
type Creel interface {
	// ReadAll hands the program's unread mail to handle and acknowledges it only when handle returns nil.
	ReadAll(handle func([]creelengine.Message) error) error
	// PostTagged mails body to receiver carrying tags and returns the message id.
	PostTagged(receiver, body string, tags creelengine.PostTags) (int64, error)
	// Ask mails body to receiver as a question carrying tags and returns the message id.
	Ask(receiver, body string, tags creelengine.PostTags) (int64, error)
	// Reply answers message id as its holder and returns the reply's id.
	Reply(id int64, text string) (int64, error)
	// SettleUnanswered settles unanswered the open question id the program holds.
	SettleUnanswered(id int64) error
	// MarkHeld marks the posts in ids the program holds as still tended.
	MarkHeld(ids []int64) error
	// Log returns the journal entries matching filter, oldest first.
	Log(filter creelengine.LogFilter) ([]creelengine.LogEntry, error)
}

// Deps is what a relay needs of its dobby's environment.
type Deps struct {
	// Creel is the relay's creel client, signed as Sender.
	Creel Creel
	// Sender is the relay's program name.
	Sender string
	// TakeOver holds the paths the autonomy module of an older build kept its relay files at; zero takes nothing over.
	TakeOver Paths
	// TakenOverCreel is a creel client signed as that module's program.
	// The relay reads that module's mailbox through it, and answers, settles and marks the originals it took over.
	// Nil answers them through Creel, which creel refuses for an original another program holds.
	TakenOverCreel Creel
	// TakeOverOffers hands the autonomy module the draft offers the old module's record held:
	// the slugs it offered, and the start of each waiting offer's wait.
	// Nil hands none, and the autonomy module then offers each standing draft once more.
	TakeOverOffers func(offered []string, pending map[string]time.Time) error
	// Orch resolves the dobby's orch strand and reports whether one is recorded.
	Orch func() (strand string, recorded bool)
	// Level reads the autonomy reading of the run slug, or of the dobby's own worktree for the empty slug.
	// The reading holds the level, whether it read and the cell overrides read with it.
	Level func(slug string) stopclass.Reading
	// Runs lists the slugs of the runs under this dobby and reports whether the listing is known.
	// An unknown listing, such as one that has not yet succeeded, drops no entry for its run, and nil is always unknown.
	Runs func() (slugs []string, known bool)
	// StencilsDir is the directory the relay reads its stencils from.
	StencilsDir string
	// Paths holds the relay's files.
	Paths Paths
	// Record appends a hub event.
	// Nil records none.
	Record func(hubevents.Draft)
	// Hold holds the run slug with a hold whose reason is note, as `lym tender pause --hold` does.
	// Nil holds no run.
	// A hold refused because another machine owns the run returns an error wrapping ErrRunOwnedElsewhere.
	Hold func(slug, note string) error
	// Verb runs `lym` with args as a child under the relay's own program name.
	// It decodes the last envelope the child prints into envelope; a refusal is an envelope too.
	// The relay reads, files and closes the user notes of operators' steps through it, and nil files none.
	Verb func(ctx context.Context, envelope any, args ...string) error
	// RunState reads the run slug's own shed run as its status holds it now, and reports whether the status exists.
	// The relay reads it again before it forwards a review escalation or a run-watch halt line.
	// It also reads it to name the operator's step in a hold's note.
	// It reads it too to close the user note of a step an agent asked for once the run has moved on.
	// Nil reads none, so every such item goes out, a hold's note names the halt alone,
	// and an asked step's note closes only once its run leaves the dobby.
	RunState func(slug string) (status RunStatus, found bool, err error)
	// Answerer starts the answerers that take a run agent's question.
	Answerer AnswererDeps
}

// RunStatus is what the relay reads of a run's status.
type RunStatus struct {
	// State is the run's state.
	State shedengine.State
	// Halt is the halt key of the stop the run stands at, empty where the status records none.
	Halt string
	// Error is the error the run stopped on, empty for none.
	Error string
	// EscalationDecided reports that the run awaits at a review row whose escalated round holds a recorded circling decision.
	// The decision may be settled or not.
	EscalationDecided bool
	// Row is the row the run stands at.
	// RowExits is the count of its status history's entries whose outcome ends a row visit: done, reroute or skipped.
	Row      string
	RowExits int
}

// Relay is the run relay of one dobby.
// Hand and Tick are safe for concurrent use: each runs under one lock.
type Relay struct {
	deps Deps

	mu sync.Mutex
	// failing holds the steps whose last run failed, so a step logs its failure once per episode.
	failing map[string]bool
}

// New builds the relay over deps and reads nothing.
func New(deps Deps) *Relay {
	return &Relay{deps: deps, failing: map[string]bool{}}
}

// Hand takes one line the dobby would mail the orch, and mails the orch the item's instruction at every level.
// It returns dobbyengine.ErrNoOrchStrand when the orch it would mail records no strand.
// A chase line naming a question the relay already forwards is no new item.
// An item that names no sender is the dobby's own line, so its forward names the relay's program as its sender.
func (m *Relay) Hand(ctx context.Context, item Item) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if item.Sender == "" {
		item.Sender = m.deps.Sender
	}

	if questionID, isQuestionChase := dobbyengine.QuestionChaseID(item.Line); isQuestionChase {
		forwarded, err := m.forwardsOriginal(questionID)
		if err != nil {
			return err
		}
		if forwarded {
			logger.Info("relayengine: a chase line names a question the relay already forwards, so it adds no item",
				"question", questionID, "slug", item.Slug)
			return nil
		}
	}

	resolveOrch := m.deps.Orch
	if item.Orch != nil {
		resolveOrch = item.Orch
	}
	orch, recorded := resolveOrch()
	if !recorded {
		return fmt.Errorf("mail the %s item of %q: %w", item.Kind, item.Slug, dobbyengine.ErrNoOrchStrand)
	}
	return m.dispatch(ctx, item, orch)
}

// dispatch mails orch one line naming the forward file of item and records a hub event for it.
// The verdict of the item's kind picks the instruction; a kind that gives the orch no step gets the information one.
// A question goes out as a question and enters the relay record; any other item carries its topic.
// A post or notice whose run the relay holds for the operator gets the information instruction.
// A question keeps its own instruction, since its asker still waits for the answer.
// A forward carries the item's run, or its slug when the item's tags name none, so a run's teardown can drop it;
// a line about no run carries neither.
// A review escalation or run-watch halt line whose run has left that stop is dropped, and nothing is mailed.
func (m *Relay) dispatch(ctx context.Context, item Item, orch string) error {
	if m.dropSettledStop(item) {
		return nil
	}
	held := m.holdOperatorHalt(ctx, item) && item.Kind != KindQuestion
	reading := m.deps.Level(item.Slug)
	verdict, asksStep := verdictOf(item.Kind, reading)
	in := instructionOf(item.Kind, verdict, asksStep && !held)
	if in.label != infoLabel {
		in.closingStencil = closingStencilOf(item)
	}
	if in.label == string(stopclass.VerdictOperator) || putsStepToOperator(item) {
		in.reach = stopclass.OperatorReach(reading)
	}
	return m.send(item, orch, in)
}

// send writes the forward file of item under the instruction in.
// It mails orch one line naming the file and records a hub event for it.
// A question goes out as a question and enters the relay record; any other item carries its topic.
// A failure of that record after the question went out wraps errSentUnrecorded.
// A forward carries the item's run, or its slug when the item's tags name none.
func (m *Relay) send(item Item, orch string, in instruction) error {
	path, err := writeForward(m.deps.StencilsDir, m.deps.Paths, item, in)
	if err != nil {
		return fmt.Errorf("write the forward file of the %s item of %q: %w", item.Kind, item.Slug, err)
	}

	tags := creelengine.PostTags{Run: item.Tags.Run, Topic: item.Tags.Topic}
	if tags.Run == "" {
		tags.Run = item.Slug
	}
	line := forwardLine(item, path)
	if item.Kind == KindQuestion {
		tags.Topic = ""
		forwardID, err := m.deps.Creel.Ask(orch, line, tags)
		if err != nil {
			return fmt.Errorf("ask %s the %s item of %q: %w", orch, item.Kind, item.Slug, err)
		}
		entry := relayEntry{OriginalID: item.ID, TakenOver: item.takenOver, Asker: item.Sender, Run: item.Slug, Kind: string(item.Kind), Path: path}
		if err := m.addForward(forwardID, entry); err != nil {
			return fmt.Errorf("record the forward of question #%d: %w: %w", item.ID, errSentUnrecorded, err)
		}
	} else if _, err := m.deps.Creel.PostTagged(orch, line, tags); err != nil {
		return fmt.Errorf("mail %s the %s item of %q: %w", orch, item.Kind, item.Slug, err)
	}
	m.record(item.Slug, fmt.Sprintf("mailed %s the %s item with its %s instruction", orch, item.Kind, in.label),
		fmt.Sprintf("the %s verdict of the item's kind", in.label))
	return nil
}

// forwardLinePrefix opens every line the relay mails the orch.
const forwardLinePrefix = "[relay]"

// forwardLine is the one line mailed to the orch: the item's kind and slug, then the forward file's path.
func forwardLine(item Item, path string) string {
	if item.Slug == "" {
		return fmt.Sprintf("%s %s: %s", forwardLinePrefix, item.Kind, path)
	}
	return fmt.Sprintf("%s %s %s: %s", forwardLinePrefix, item.Kind, item.Slug, path)
}

// record appends a lym-settle hub event of the relay for entry slug, and does nothing without a recorder.
func (m *Relay) record(slug, what, why string) {
	m.recordDelivered(slug, what, why, "")
}

// recordDelivered appends a lym-settle hub event of the relay for entry slug carrying delivery.
// An empty delivery marks an event no report lists, and without a recorder it does nothing.
func (m *Relay) recordDelivered(slug, what, why, delivery string) {
	if m.deps.Record == nil {
		return
	}
	m.deps.Record(hubevents.Draft{
		Actor:    m.deps.Sender,
		Entry:    hubevents.Entry{Slug: slug},
		Kind:     hubevents.KindSettle,
		What:     what,
		Why:      why,
		Class:    hubevents.ClassLymSettle,
		Delivery: delivery,
	})
}

// noteStep logs err once when step's run fails after one that succeeded, clears the mark on success, and returns err.
func (m *Relay) noteStep(step string, err error) error {
	if err == nil {
		delete(m.failing, step)
		return nil
	}
	if !m.failing[step] {
		m.failing[step] = true
		logger.Warn("relayengine: a tick step failed", "step", step, "error", err)
	}
	return err
}
