// dobbyreminder.go fills the seams of the reminders chores send by mail, over the hub's board and its creel.

package beamcli

import (
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchcli"
)

// hubReminders returns the reminder seams of the prime's dobby over the hub of prime.
// The mail is signed with that dobby's program name.
func hubReminders(prime *lymcwd.Location) dobbyengine.ReminderDeps {
	return dobbyengine.ReminderDeps{
		Due: func(now time.Time) ([]boardengine.Reminder, error) {
			board, err := boardengine.OpenHub(prime.HubPath)
			if err != nil {
				return nil, err
			}
			return board.DueReminders(now)
		},
		Receiver: func(reminder boardengine.Reminder) (dobbyengine.ReminderReceiver, error) {
			return reminderReceiver(prime, reminder)
		},
		UnreadSince: func(strand string) (time.Time, error) {
			client, err := creelcli.NewProgramClient(prime, dobbyProgram)
			if err != nil {
				return time.Time{}, err
			}
			return client.UnreadSince(strand)
		},
		Post: func(receiver, line string) error {
			client, err := creelcli.NewProgramClient(prime, dobbyProgram)
			if err != nil {
				return err
			}
			_, err = client.Post(receiver, line)
			return err
		},
		Record: func(chore string, due time.Time) error {
			board, err := boardengine.OpenHub(prime.HubPath)
			if err != nil {
				return err
			}
			return board.RecordReminder(chore, due)
		},
	}
}

// reminderReceiver finds the strand reminder goes to in the hub of prime:
// the one it names, or else the orch that serves its chore.
func reminderReceiver(prime *lymcwd.Location, reminder boardengine.Reminder) (dobbyengine.ReminderReceiver, error) {
	ownOrch, _, err := orchcli.OrchStrandOf(prime)
	if err != nil {
		return dobbyengine.ReminderReceiver{}, err
	}
	name := reminder.Receiver
	switch {
	case name != "":
	case reminder.DrivingBeam == "":
		name = ownOrch
	default:
		beam, err := pairLocation(prime, reminder.DrivingBeam)
		if err != nil {
			return dobbyengine.ReminderReceiver{}, err
		}
		if name, _, err = orchcli.OrchStrandOf(beam); err != nil {
			return dobbyengine.ReminderReceiver{}, err
		}
	}
	toPrimeOrch := reminder.Receiver == "" && reminder.DrivingBeam == ""
	receiver := dobbyengine.ReminderReceiver{Name: name, OwnOrch: toPrimeOrch || (name != "" && name == ownOrch)}
	strands, err := creelcli.HubStrands(prime.HubPath)
	if err != nil {
		return dobbyengine.ReminderReceiver{}, err
	}
	receiver.Live = slices.ContainsFunc(strands, func(strand creelengine.Strand) bool { return strand.Live && strand.Name == name })
	return receiver, nil
}
