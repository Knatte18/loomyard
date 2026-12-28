// Package sleepjournal reads the machine's suspends and hibernates from systemd-sleep's journal entries.
// It offers the journalctl argument list that prints them, and turns the output into sleep intervals.
// From one journalctl run, its output, standard error and exit error, it gives the sleeps.
// When none were read, it gives a clause saying why, and it says whether the journal was read at all.
// A journal the user may not read, which journalctl signals on standard error with exit status 0, is unread.
// So is a journal whose sleep operations all lack their start or their return.
// The package spawns no process: the caller runs journalctl.
// It imports the standard library only.
package sleepjournal
