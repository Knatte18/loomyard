// followup.go keeps the follow-up note of each study: the user note its result reaches the operator through.
// It files the note when a research task is released, and tracks whether the task's run has written it.

package boardengine

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Knatte18/loomyard/internal/runprofile"
)

// The board.json keys of the fields that hold a study's follow-up note.
// Only followupOffKey is an upsert payload key.
const (
	followupKey        = "followup"
	followupWrittenKey = "followup_written"
	followupStubKey    = "followup_stub"
	followupOffKey     = "followup_off"
)

// The parts of a follow-up note's slug.
const (
	// followupNoteSuffix ends the slug.
	followupNoteSuffix = "-decisions"
	// followupNoteHashDigits is the count of hex digits of the task slug's SHA-256 a cut slug carries.
	followupNoteHashDigits = 6
)

// OpenFollowup returns the slug of the open follow-up note of the task slug names in tasks.
// It returns "" when the task has none, or when the note is closed or off the board.
func OpenFollowup(tasks []Task, slug string) string {
	bySlug := tasksBySlug(tasks)
	note := bySlug[slug].Followup
	if note == "" || !isOpenNote(bySlug[note]) {
		return ""
	}
	return note
}

// UnfilledFollowup returns the slug of the open follow-up note that the run of the task slug names has not written yet.
// It returns "" when no such note waits for its text.
func UnfilledFollowup(tasks []Task, slug string) string {
	if tasksBySlug(tasks)[slug].FollowupWritten {
		return ""
	}
	return OpenFollowup(tasks, slug)
}

// isOpenNote reports whether t is a note that is neither done nor abandoned.
func isOpenNote(t Task) bool {
	return t.Kind == KindNote && !isDone(t) && statusText(t.Status) != StatusAbandoned
}

// owesFollowup reports whether a release of t files a follow-up note.
// A research task owes one, bar an evaluation, a groundwork study, a branch review and a task that switched it off.
func owesFollowup(t Task) bool {
	return t.Kind == KindTask && slices.Contains(t.Labels, LabelResearch) &&
		!t.Evaluation && t.Profile != runprofile.GroundworkProfile && t.OriginBranch == "" && !t.FollowupOff
}

// keepsFollowup reports whether t still holds on to the follow-up note recorded on it.
// A task that runs or is done keeps its note whatever else changes on it.
func keepsFollowup(t Task) bool {
	if t.Kind != KindTask {
		return false
	}
	return IsRunStatus(t.Status) || isDone(t) || (owesFollowup(t) && statusText(t.Status) != StatusAbandoned)
}

// settleFollowups brings the follow-up notes in store in line with what the write did to its entries.
// loaded holds the entries before the write, under the slugs a rename gave them.
// Each task the write releases, or starts from the release queue, has a note of its own afterwards when it owes one,
// and a note no run or person has written leaves with a task that was given up or removed.
// It refuses a run's own session that closes or removes the open note of its task, or takes its user label.
func (b *Board) settleFollowups(loaded []Task, store *Store, now time.Time) error {
	run := hubRunSlug(b.strandName, b.hubShortname)
	before := tasksBySlug(loaded)
	if note := OpenFollowup(loaded, run); note != "" {
		kept := tasksBySlug(store.tasks)[note]
		if !isOpenNote(kept) || isUserStep(before[note]) && !isUserStep(kept) {
			return fmt.Errorf("the session %s cannot close, remove or relabel note %q, the follow-up note of its own task: only the operator settles it, or an orch on their word; "+
				"way forward: leave the note open under its %s label, and write what the study found in its body with `lym board upsert`", b.strandName, note, UserType)
		}
	}
	keepFollowupFacts(before, store.tasks)
	markFollowupsWritten(run, before, store.tasks, store.bodyGiven)
	store.dropFollowups(loaded)
	store.fileFollowups(before, now)
	store.markStubsCanWait()
	assignHandles(store.tasks, store.vocab)
	return nil
}

// keepFollowupFacts gives each task of after the follow-up facts it has in before.
// A task whose run starts has written nothing yet.
func keepFollowupFacts(before map[string]Task, after []Task) {
	for i := range after {
		prior, existed := before[after[i].Slug]
		if !existed || after[i].Kind != KindTask {
			continue
		}
		starts := IsRunStatus(after[i].Status) && !IsRunStatus(prior.Status)
		after[i].Followup = prior.Followup
		after[i].FollowupWritten = prior.FollowupWritten && !starts
	}
}

// markFollowupsWritten clears the stub mark of each note of after whose body differs from before.
// bodyGiven holds the slugs the write gave a body, the same text as before included.
// The follow-up note of the task run counts as written when it holds text the write changed.
// It also counts when the write gave the same text to a note without the stub mark.
// An empty run is a session of no run.
func markFollowupsWritten(run string, before map[string]Task, after []Task, bodyGiven map[string]bool) {
	written := map[string]bool{}
	for i := range after {
		prior, existed := before[after[i].Slug]
		if !existed || after[i].Kind != KindNote {
			continue
		}
		switch {
		case prior.Body != after[i].Body:
			after[i].FollowupStub = false
		case !bodyGiven[after[i].Slug] || after[i].FollowupStub:
			continue
		}
		written[after[i].Slug] = strings.TrimSpace(after[i].Body) != ""
	}
	for i := range after {
		if run != "" && after[i].Slug == run && written[after[i].Followup] {
			after[i].FollowupWritten = true
		}
	}
}

// dropFollowups takes the recorded note from each task of loaded that no longer keeps one.
// It removes the note when it still holds the text lym filed.
// A note that stays stops waiting on a task that was abandoned or is no longer a task.
// A task pruned once it was done leaves its note standing.
func (s *Store) dropFollowups(loaded []Task) {
	for _, prior := range loaded {
		if prior.Followup == "" {
			continue
		}
		i, found := s.index(prior.Slug)
		if found && keepsFollowup(s.tasks[i]) || !found && isDone(prior) {
			continue
		}
		if found {
			s.tasks[i].Followup, s.tasks[i].FollowupWritten = "", false
		}
		recorded := slices.ContainsFunc(s.tasks, func(t Task) bool { return t.Followup == prior.Followup })
		if note, held := s.GetTask(prior.Followup); held && !recorded && note.FollowupStub && isOpenNote(note) {
			// The note was found, which is all the removal asks for.
			_ = s.removeEntry(note.Slug, true)
		}
		if found {
			s.dropUnmetWait(prior.Followup, prior.Slug)
		}
	}
}

// dropUnmetWait takes slug out of the depends_on of note when the entry slug was abandoned or is no longer a task.
// Such a wait is never met.
func (s *Store) dropUnmetWait(note, slug string) {
	i, held := s.index(note)
	j, found := s.index(slug)
	if !held || !found || s.tasks[j].Kind == KindTask && statusText(s.tasks[j].Status) != StatusAbandoned {
		return
	}
	s.tasks[i].DependsOn = slices.DeleteFunc(slices.Clone(s.tasks[i].DependsOn), func(waited string) bool { return waited == slug })
}

// fileFollowups gives a follow-up note to each task that owes one, has none and stands in the release queue.
// A task that left that queue for its run in this write counts as standing in it.
// An open user note that already waits on the task becomes its note, and a new one is filed otherwise.
// A done task that is released again gets a note for its new run.
func (s *Store) fileFollowups(before map[string]Task, now time.Time) {
	for i := range s.tasks {
		task := s.tasks[i]
		prior, existed := before[task.Slug]
		if existed && isDone(prior) && releases(prior, existed, task) {
			task.Followup, task.FollowupWritten = "", false
		}
		started := existed && Queued(prior) && IsRunStatus(task.Status)
		if task.Followup == "" && owesFollowup(task) && (Queued(task) || started) {
			task.Followup = s.waitingUserNote(task.Slug)
			if task.Followup == "" {
				task.Followup = s.fileFollowup(task, now)
			}
		}
		s.tasks[i] = task
	}
}

// waitingUserNote returns the slug of the first open user note that waits on the entry slug, "" for none.
func (s *Store) waitingUserNote(slug string) string {
	for _, note := range s.tasks {
		if isUserStep(note) && isOpenNote(note) && slices.Contains(note.DependsOn, slug) {
			return note.Slug
		}
	}
	return ""
}

// fileFollowup adds the follow-up note of task to the store and returns its slug.
// The note joins the project of the task while that project takes members.
func (s *Store) fileFollowup(task Task, now time.Time) string {
	slug := followupNoteSlug(task.Slug, followupNoteSuffix)
	for number := 2; ; number++ {
		if _, taken := s.index(slug); !taken {
			break
		}
		slug = followupNoteSlug(task.Slug, fmt.Sprintf("%s-%d", followupNoteSuffix, number))
	}
	note := Task{
		ID: s.nextID(), Slug: slug, Kind: KindNote, Labels: []string{UserType}, Issues: []int{}, DependsOn: []string{task.Slug},
		Title:   "Settle the findings of " + task.Slug,
		Brief:   fmt.Sprintf("What the study %s found, and what it asks the operator to decide", task.Slug),
		Body:    followupStubBody(task),
		Project: openProjectOfRun(tasksBySlug(s.tasks), task.Slug),
		Created: entryTime(now), Revised: entryTime(now),
		OutsiderText: task.OutsiderText, FollowupStub: true,
	}
	if task.Isolated {
		// No entry may wait on an isolated task.
		note.DependsOn = []string{}
	}
	s.tasks = append(s.tasks, note)
	return slug
}

// markStubsCanWait marks as one that can wait each unmarked note under an approved goal that holds the text lym filed.
func (s *Store) markStubsCanWait() {
	goals := s.goals()
	for i, note := range s.tasks {
		// An unmarked note would hold the goal, and with it the start of the study it follows.
		if note.Kind == KindNote && note.FollowupStub && note.GoalNeed == "" && goals.Approved(note.Slug) {
			s.tasks[i].GoalNeed = GoalNeedCanWait
		}
	}
}

// followupStubBody returns the text a follow-up note holds until the run of task writes it.
func followupStubBody(task Task) string {
	return fmt.Sprintf("This note follows the study `%s`: %s.\n\n"+
		"lym filed it when the study was released, and the study's run has not written it yet.\n"+
		"The run replaces this text with where the result stands and each finding that asks for a decision, with its advice.\n"+
		"When no finding asks for one, the text says so and gives the conclusion.\n", task.Slug, strings.TrimRight(task.Title, "."))
}

// followupNoteSlug returns slug followed by suffix when that fits the board's slug length.
// Otherwise it is slug cut at a rune boundary, with no trailing hyphen, then a hash of the whole slug and the suffix.
// Two task slugs sharing their cut therefore name two notes.
func followupNoteSlug(slug, suffix string) string {
	if len(slug)+len(suffix) <= MaxSlugLength {
		return slug + suffix
	}
	sum := sha256.Sum256([]byte(slug))
	tail := "-" + hex.EncodeToString(sum[:])[:followupNoteHashDigits] + suffix
	room := MaxSlugLength - len(tail)
	for room > 0 && !utf8.RuneStart(slug[room]) {
		room--
	}
	return strings.TrimRight(slug[:room], "-") + tail
}
