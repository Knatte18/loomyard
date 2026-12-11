// module.go declares the autonomy module, its creel and environment seams, and its dispatch of one item to the orch.

package autonomyengine

import (
	"context"
	"fmt"
	"sync"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// Creel is the creel calls the module makes as its program.
type Creel interface {
	// ReadAll hands the module's unread mail to handle and acknowledges it only when handle returns nil.
	ReadAll(handle func([]creelengine.Message) error) error
	// PostTagged mails body to receiver carrying tags and returns the message id.
	PostTagged(receiver, body string, tags creelengine.PostTags) (int64, error)
	// Ask mails body to receiver as a question carrying tags and returns the message id.
	Ask(receiver, body string, tags creelengine.PostTags) (int64, error)
	// Reply answers message id as its holder and returns the reply's id.
	Reply(id int64, text string) (int64, error)
	// SettleUnanswered settles unanswered the open question id the module holds.
	SettleUnanswered(id int64) error
	// MarkHeld marks the posts in ids the module holds as still tended.
	MarkHeld(ids []int64) error
	// Log returns the journal entries matching filter, oldest first.
	Log(filter creelengine.LogFilter) ([]creelengine.LogEntry, error)
}

// Deps is what a module needs of its dobby's environment.
type Deps struct {
	// Creel is the module's creel client, signed as Sender.
	Creel Creel
	// Sender is the module's program name.
	Sender string
	// Orch resolves the dobby's orch strand and reports whether one is recorded.
	Orch func() (strand string, recorded bool)
	// Level reads the autonomy level of the run slug, or of the dobby's own worktree for the empty slug.
	// It reports whether the level read.
	Level func(slug string) (level stopclass.Level, read bool)
	// Runs lists the slugs of the runs under this dobby and reports whether the listing is known.
	// An unknown listing, such as one that has not yet succeeded, drops no entry for its run, and nil is always unknown.
	Runs func() (slugs []string, known bool)
	// StencilsDir is the directory the module reads its stencils from.
	StencilsDir string
	// Paths holds the module's files.
	Paths Paths
	// Record appends a hub event.
	// Nil records none.
	Record func(hubevents.Draft)
	// Board opens the hub's board, its writes signed as Sender, with the board config it was opened from.
	// The module reads the draft tasks it offers the orch through it; nil offers none.
	Board func() (*boardengine.Board, boardengine.Config, error)
	// Beam is the slug of the dobby's beam, empty for the prime's dobby; the module offers only the draft tasks under it.
	Beam string
	// Hold holds the run slug with a hold whose reason is note, as `lym tender pause --hold` does.
	// Nil holds no run.
	// A hold refused because another machine owns the run returns an error wrapping ErrRunOwnedElsewhere.
	Hold func(slug, note string) error
	// Slack posts one line to the hub's Slack program; nil posts none.
	Slack func(ctx context.Context, line string) error
	// HeldRound reads the review round the run slug awaits at.
	// It reports whether no accept or continue passes the round, with the hold note naming why.
	HeldRound func(slug string) (note string, held bool, err error)
	// RunState reads the run slug's own shed run as its status holds it now:
	// its state, and the halt key of the stop it stands at, empty where the status records none.
	// It reports whether the status exists.
	// The module reads it again before it forwards a review escalation or a run-watch halt line.
	// Nil reads none, so every such item goes out.
	RunState func(slug string) (state shedengine.State, halt string, found bool, err error)
	// Answerer starts the answerers that take a run agent's question where the answerer-start row gives lym the start.
	Answerer AnswererDeps
}

// Module is the autonomy module of one dobby.
// Hand and Tick are safe for concurrent use: each runs under one lock.
type Module struct {
	deps Deps

	mu sync.Mutex
	// failing holds the steps whose last run failed, so a step logs its failure once per episode.
	failing map[string]bool
}

// New builds the module over deps and reads nothing.
func New(deps Deps) *Module {
	return &Module{deps: deps, failing: map[string]bool{}}
}

// Hand takes one line the dobby would mail the orch.
// At a level where the module does not route, the line goes out by the item's own post.
// Otherwise the module mails the orch the item's instruction.
// It returns dobbyengine.ErrNoOrchStrand when the orch it would mail records no strand.
// A chase line naming a question the module already forwards is no new item.
func (m *Module) Hand(ctx context.Context, item Item) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if questionID, isQuestionChase := dobbyengine.QuestionChaseID(item.Line); isQuestionChase {
		forwarded, err := m.forwardsOriginal(questionID)
		if err != nil {
			return err
		}
		if forwarded {
			logger.Info("autonomyengine: a chase line names a question the module already forwards, so it adds no item",
				"question", questionID, "slug", item.Slug)
			return nil
		}
	}

	level, read := m.deps.Level(item.Slug)
	if stopclass.Decide(stopclass.ActionAutonomyRoute, level, read) != stopclass.VerdictLym {
		return item.Direct()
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
// The row of the item's kind at the item's level picks the instruction; a kind no row covers gets the information one.
// A question goes out as a question and enters the relay record; any other item carries its topic.
// A post or notice whose run the module holds for a held round gets the information instruction.
// A question keeps its row's instruction, since its asker still waits for the answer.
// A forward carries the item's run, or its slug when the item's tags name none, so a run's teardown can drop it;
// a line about no run carries neither.
// A review escalation or run-watch halt line whose run has left that stop is dropped, and nothing is mailed.
func (m *Module) dispatch(ctx context.Context, item Item, orch string) error {
	if m.dropSettledStop(item) {
		return nil
	}
	held := m.holdHeldRound(ctx, item) && item.Kind != KindQuestion
	verdict := stopclass.VerdictNone
	row, covered := rowOf(item.Kind)
	if covered {
		level, read := m.deps.Level(item.Slug)
		verdict = stopclass.Decide(row, level, read)
	}
	in := instructionOf(item.Kind, verdict, covered && !held)
	if in.label != infoLabel {
		in.closingStencil = m.closingStencilOf(item)
	}
	return m.send(item, orch, in)
}

// send writes the forward file of item under the instruction in.
// It mails orch one line naming the file and records a hub event for it.
// A question goes out as a question and enters the relay record; any other item carries its topic.
// A failure of that record after the question went out wraps errSentUnrecorded.
// A forward carries the item's run, or its slug when the item's tags name none;
// an item about no entry, such as an offer of several drafts, carries neither.
func (m *Module) send(item Item, orch string, in instruction) error {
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
		if err := m.addForward(forwardID, relayEntry{OriginalID: item.ID, Asker: item.Sender, Run: item.Slug, Kind: string(item.Kind), Path: path}); err != nil {
			return fmt.Errorf("record the forward of question #%d: %w: %w", item.ID, errSentUnrecorded, err)
		}
	} else if _, err := m.deps.Creel.PostTagged(orch, line, tags); err != nil {
		return fmt.Errorf("mail %s the %s item of %q: %w", orch, item.Kind, item.Slug, err)
	}
	m.record(item.Slug, fmt.Sprintf("mailed %s the %s item with its %s instruction", orch, item.Kind, in.label),
		fmt.Sprintf("the %s verdict of the item's row", in.label))
	return nil
}

// closingStencilOf returns the stencil of the rule that ends item's instruction at the level of its run, or "" for none.
// It carries the rules that differ between levels sharing one verdict.
func (m *Module) closingStencilOf(item Item) string {
	level, read := m.deps.Level(item.Slug)
	lymTakes := func(action stopclass.Action) bool {
		return stopclass.Decide(action, level, read) == stopclass.VerdictLym
	}
	switch {
	case item.Kind == KindChase && lymTakes(stopclass.ActionKnockOff):
		return chasePostedStencilName
	case item.Kind == KindChase:
		return chaseRelayedStencilName
	case item.Kind == KindQuestion && lymTakes(stopclass.ActionAnswererStart):
		return questionNarrowStencilName
	}
	return ""
}

// forwardLine is the one line mailed to the orch: the item's kind and slug, then the forward file's path.
func forwardLine(item Item, path string) string {
	if item.Slug == "" {
		return fmt.Sprintf("[autonomy] %s: %s", item.Kind, path)
	}
	return fmt.Sprintf("[autonomy] %s %s: %s", item.Kind, item.Slug, path)
}

// record appends a lym-settle hub event of the module for entry slug, and does nothing without a recorder.
func (m *Module) record(slug, what, why string) {
	m.recordDelivered(slug, what, why, "")
}

// recordDelivered appends a lym-settle hub event of the module for entry slug carrying delivery.
// An empty delivery marks an event no report lists, and without a recorder it does nothing.
func (m *Module) recordDelivered(slug, what, why, delivery string) {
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
func (m *Module) noteStep(step string, err error) error {
	if err == nil {
		delete(m.failing, step)
		return nil
	}
	if !m.failing[step] {
		m.failing[step] = true
		logger.Warn("autonomyengine: a tick step failed", "step", step, "error", err)
	}
	return err
}
