// recurmail.go holds the chores that send their note as a reminder by mail instead of filing a task.
// It judges the kind and the receiver a write gives a chore, lists the reminders due, and records one that was sent.

package boardengine

import (
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
)

// The kinds of chore that recur_kind names.
const (
	// RecurTask files a task, and is stored as the empty value.
	RecurTask = "task"
	// RecurMail sends the note's title and body as mail and files no task.
	RecurMail = "mail"
)

// The board.json and payload keys of Task.RecurKind and Task.RecurTo.
const (
	recurKindKey = "recur_kind"
	recurToKey   = "recur_to"
)

// recurKindText names what chore does when it is due, as its line begins: file a task, or mail a receiver.
func recurKindText(chore Task) string {
	switch {
	case chore.RecurKind != RecurMail:
		return RecurTask
	case chore.RecurTo == "":
		return "mail to the orch"
	}
	return "mail to " + chore.RecurTo
}

// checkRecurKind refuses a recur_kind of no known name.
// It also refuses a receiver on a chore that sends no mail, and a receiver that is no full strand name.
func checkRecurKind(t Task) error {
	if t.RecurKind != "" && t.RecurKind != RecurMail {
		return fmt.Errorf("note %q has %s %q, and a chore is of kind %s or %s; way forward: set one of those",
			t.Slug, recurKindKey, t.RecurKind, RecurTask, RecurMail)
	}
	if t.RecurTo == "" {
		return nil
	}
	if t.RecurKind != RecurMail {
		return fmt.Errorf("note %q has %s %q and files a task, and only a chore of kind %s has a receiver; way forward: set %s to %q in the same write, or set %s to \"\"",
			t.Slug, recurToKey, t.RecurTo, RecurMail, recurKindKey, RecurMail, recurToKey)
	}
	if _, err := agentname.Parse(t.RecurTo); err != nil {
		return fmt.Errorf("note %q has a %s that is no strand's full name: %w; way forward: give a name such as ly:orch or ly:my-task:loom, or \"\" for the orch that serves the note",
			t.Slug, recurToKey, err)
	}
	return nil
}

// checkRecurReceivers refuses a receiver of another hub than hubShortname's that the write gives a chore.
// An empty hubShortname passes every receiver.
func checkRecurReceivers(hubShortname string, loaded, after []Task) error {
	if hubShortname == "" {
		return nil
	}
	loadedBySlug := tasksBySlug(loaded)
	for _, chore := range after {
		if chore.RecurTo == "" || chore.RecurTo == loadedBySlug[chore.Slug].RecurTo {
			continue
		}
		receiver, err := agentname.Parse(chore.RecurTo)
		if err != nil {
			return err
		}
		if receiver.Shortname != hubShortname {
			return fmt.Errorf("note %q has %s %q, a strand of the hub %s, and a chore mails only the strands of its own hub, %s; way forward: name a strand of %s, or set %s to \"\" for the orch that serves the note",
				chore.Slug, recurToKey, chore.RecurTo, receiver.Shortname, hubShortname, hubShortname, recurToKey)
		}
	}
	return nil
}

// Reminder is the mail a chore of kind RecurMail owes.
type Reminder struct {
	// Chore is the chore's slug and Handle its handle.
	Chore, Handle string
	Title, Body   string
	// Receiver is the full name of the strand it goes to, empty for the orch that serves the chore.
	Receiver string
	// DrivingBeam is the slug of the self-driven beam whose orch serves the chore, empty for the prime.
	DrivingBeam string
	// OutsiderText marks a text that holds words of an account the hub does not trust.
	OutsiderText bool
}

// DueReminders returns the reminder each chore of kind RecurMail owes at now, in board order.
func (b *Board) DueReminders(now time.Time) ([]Reminder, error) {
	store, err := b.loadStore()
	if err != nil {
		return nil, err
	}
	parks, goals := NewParks(store.tasks), store.goals()
	var due []Reminder
	for _, note := range store.tasks {
		if note.RecurKind != RecurMail {
			continue
		}
		if _, owed := recurDue(note, parks, goals, now); owed {
			due = append(due, Reminder{Chore: note.Slug, Handle: note.Handle, Title: note.Title, Body: note.Body,
				Receiver: note.RecurTo, DrivingBeam: DrivingBeam(store.tasks, note.Slug), OutsiderText: note.OutsiderText})
		}
	}
	return due, nil
}

// RecordReminder stamps the chore named chore with the reminder that was due at due and is sent.
// It writes nothing for a chore that is gone, sends no mail any more or owed nothing at due.
func (b *Board) RecordReminder(chore string, due time.Time) error {
	why := fmt.Sprintf("chore %s sent the reminder due at %s", chore, due.UTC().Format(time.RFC3339))
	_, _, err := b.WithWhy(why).boardCriticalSection(func(store *Store) (any, error) {
		index, found := store.index(chore)
		if !found || store.tasks[index].RecurKind != RecurMail {
			return noWrite{}, nil
		}
		key, owed := recurOwed(store.tasks[index], due)
		if !owed {
			return noWrite{}, nil
		}
		store.tasks[index].RecurFiled, store.tasks[index].RecurFiledAt = key, entryTime(due)
		return nil, nil
	}, nil)
	return err
}
