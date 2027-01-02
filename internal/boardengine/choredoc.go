// choredoc.go holds the package documentation's section on chores:
// what makes a note a chore, when it files a task or sends mail, and what a write of one may change.

// # Chores
//
// A note whose recur field names a period, daily, weekly or monthly, or an interval such as `2h` is a chore.
// It carries the chore type label.
// The board sets that label itself, in place of the type label a write gives the note, and keeps that type as recur_type.
// A load does the same to a stored note with recur, and the next write stores it.
// A note that loses its recur gets that type label back.
// A write that gives the chore label to an entry with no recur is refused.
//
// Board.FileRecurring files one task from a chore for the period that holds when it is called, read in UTC.
// A week is an ISO week, and a period no call fell in gets no task.
// A chore whose recur_at names a day and clock time acts at that time instead, `06:00`, `Monday 06:00` or `15 06:00`.
// Its time and its period are read in the location of the time the caller gives, the local one of the prime's machine.
// A day the month lacks is its last day.
// The first call at or after the last such time files its task, however late,
// and the times before that one which no call followed get none.
// recur_set is when recur or recur_at last changed, and a time before it files nothing.
// A period files one task at most, so a change of recur or recur_at waits for the next period without one.
//
// A chore with an interval files its first task at the first call, and the next once the interval has passed since.
// However many intervals passed with no call, one task is filed.
// A changed interval counts from the last filing too.
// Such a chore files nothing while the newest task it filed is neither done nor abandoned.
// The interval is stored in one form, `90m` as `1h30m`, and a write refuses recur_at beside it.
// ShortIntervalNotice says how often a chore really acts when its interval is below RecurCheckInterval.
//
// A chore whose recur_kind is mail files no task: it sends its title and body as mail, by the same periods and intervals.
// The open-task rule does not hold for it.
// Board.DueReminders lists the mail owed, and Board.RecordReminder stamps the chore once its mail is sent.
// recur_to names the receiver, a strand of the board's hub, and the orch that serves the note gets the mail without it.
// A write refuses recur_to on a chore that files tasks, and a receiver of another hub.
//
// The task's slug is the note's, a hashed fitting form of an unfit one, with a key appended:
// its period's, such as `-2026w51`, or for an interval the filing's own, `-t` and its Unix time in base 36.
// It takes the note's title, brief, body, recipe, motif_reason and outsider mark.
// Its labels are the note's with recur_type in place of the chore type, and its chore field names the note.
// It takes the note's run_settings, profile, account, dossiers, followup_off and project too, bar a project that is done.
// A note with lean_quotes gives it those and its touches.
// The one write that files it releases it and stamps the key on the note as recur_filed.
// It stamps the time as recur_filed_at too.
// Recurrence is the line and the next time every listing shows of a chore:
// whether it files a task or mails whom, how often, when last, and when next or the open task it waits for.
// A note that is done or under a park files and mails nothing,
// and a period whose slug the board already holds is stamped with no task filed.
// A write refuses recur on any entry but a note, on a Sketch, a recur or a recur_at of another form,
// and a note whose slug leaves no room within MaxSlugLength for the longest key, a rename to such a slug included.
// A recurring note releases tasks or sends mail with no further act.
// Only the operator or an orch therefore sets recur, recur_at, recur_kind or recur_to, or reopens a done recurring note.
// The same holds for a change to a field its task or its mail copies.
// Any session clears recur.
// recur_type, recur_filed, recur_filed_at and recur_set are output only.
// All the recur keys are cleared with recur, and the replay merges each as a field.
package boardengine
