// journal.go holds the append-only journal: the record shape, the day files,
// the writer that syncs each line to disk, and the retention that carries live state forward.

package creelengine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// Journal event names.
const (
	eventPosted   = "posted"
	eventReminded = "reminded"
	eventRead     = "read"
	// eventForwarded moves a message to another holder.
	// It is read and never written: only the journal of an older binary holds one.
	eventForwarded   = "forwarded"
	eventReturned    = "returned"
	eventUndelivered = "undelivered"
	eventDelivered   = "delivered"
	eventSending     = "sending"
	// eventRequeued records that a send failed in a way that is retried, so its inject is back in the queue.
	eventRequeued    = "requeued"
	eventInjected    = "injected"
	eventUnconfirmed = "unconfirmed"
	eventExpired     = "expired"
	eventAged        = "aged"
	eventInterrupted = "interrupted"
	// eventStalled marks a receiver whose delivery waits on a stall reason that changed.
	eventStalled = "stalled"
	eventHeld    = "held"
	// eventRenewed marks the same owner extending its live hold.
	// It carries the new expiry and is not logged as an event.
	eventRenewed  = "renewed"
	eventReleased = "released"
	// eventCarried is written by retention: a snapshot of an entry whose original lines are about to be deleted.
	eventCarried = "carried"
	// eventHighWater opens every day file with the largest id issued so far.
	eventHighWater = "high-water"
	// eventOutbound records a message a strand of this hub posted to a strand of another hub.
	// It is held in the outbound map and never in the mail pool.
	eventOutbound = "outbound"
	// eventRemoteDelivered records that the receiving hub's daemon accepted an outbound message, with the id it gave it.
	eventRemoteDelivered = "remote-delivered"
	// eventOutboundReturned records that an outbound message ended undelivered, with the reason.
	eventOutboundReturned = "outbound-returned"
	// eventInbound records mail from a strand of another hub,
	// which the pool holds as unread mail stamped with its sending hub.
	eventInbound = "inbound"
	// eventDropped records mail from another hub that was dropped, never delivered to any agent.
	eventDropped = "dropped"
	// eventMachineOutbound records a message an orch of this hub posted to an orch of another machine;
	// it is held in the outbound map and never in the mail pool.
	eventMachineOutbound = "machine-outbound"
	// eventMachineHeld records the reason the Slack relay holds a machine-outbound message,
	// written when the reason changes.
	eventMachineHeld = "machine-held"
	// eventMachineDelivered records that the relay posted a machine-outbound message to Slack.
	// It carries the post's Slack timestamp.
	eventMachineDelivered = "machine-delivered"
	// eventMachineReturned records that a machine-outbound message ended undelivered, with the reason.
	eventMachineReturned = "machine-returned"
	// eventMachineInbound records mail from an orch of another machine.
	// The pool holds it as unread mail stamped with its sending machine.
	eventMachineInbound = "machine-inbound"
)

// Kinds of a posted record.
const (
	kindMail   = "mail"
	kindReply  = "reply"
	kindInject = "inject"
)

const (
	// journalRetention is how old a day file grows before retention carries its live state forward and deletes it.
	journalRetention = 7 * 24 * time.Hour
	dayLayout        = "2006-01-02"
	journalSuffix    = ".jsonl"
)

// journalFileName matches a day file name: four, two and two digits joined by dashes, then the journal suffix.
var journalFileName = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}\.jsonl$`)

// record is one journal line.
// A reader ignores keys it does not know, so a newer binary's fields never refuse a load.
type record struct {
	Event string    `json:"event"`
	At    time.Time `json:"at"`
	// ID is a message or inject id.
	// A high-water record carries the largest id issued.
	ID int64 `json:"id,omitempty"`
	// From is the sender of a posted record.
	From string `json:"from,omitempty"`
	// Envelope is what creel saw of an external sender: parent process, terminal and working directory.
	Envelope string `json:"envelope,omitempty"`
	// To is the receiver or holder the record concerns.
	To string `json:"to,omitempty"`
	// By is the party that acted: the reader, forwarder or hold owner.
	By   string `json:"by,omitempty"`
	Kind string `json:"kind,omitempty"`
	// Body is a message body or an inject's text.
	Body string `json:"body,omitempty"`
	// Command and Argument are a command inject's command and its argument.
	// A record without them is a text inject.
	Command  CommandName `json:"command,omitempty"`
	Argument string      `json:"argument,omitempty"`
	ReplyTo  int64       `json:"reply_to,omitempty"`
	Path     []string    `json:"path,omitempty"`
	// ExpectReply marks a posted record, or a carried snapshot of one, whose message expects a reply.
	ExpectReply bool `json:"expect_reply,omitempty"`
	// Replied says a carried snapshot's message was answered.
	// Unanswered is the reason such a message was settled unanswered, empty while none.
	Replied    bool   `json:"replied,omitempty"`
	Unanswered string `json:"unanswered,omitempty"`
	// Chase is the chase number of a chase's posted record and of a chased record.
	// On a carried snapshot it is the chase count of the message.
	Chase int `json:"chase,omitempty"`
	// Chased is the id of the message a chase's posted record chases, and the same on a carried snapshot of a chase.
	Chased int64 `json:"chased,omitempty"`
	// ReadAt is when a carried snapshot's message was read, and MarkSeconds the chase clock at its last chase step.
	ReadAt      time.Time `json:"read_at,omitzero"`
	MarkSeconds int64     `json:"mark_s,omitempty"`
	// Receiver is the receiver that ended a returned message unread.
	Receiver string `json:"receiver,omitempty"`
	// TTLSeconds is an inject's time to live, and ConsumedSeconds the part of it already used,
	// or a message's chase clock on a chase-aged record, a chase's posted record and a carried snapshot.
	TTLSeconds      int64 `json:"ttl_s,omitempty"`
	ConsumedSeconds int64 `json:"consumed_s,omitempty"`
	// Head marks an inject queued at the head of its receiver's queue.
	Head bool `json:"head,omitempty"`
	// ExpiresAt is a hold's expiry.
	ExpiresAt time.Time `json:"expires_at,omitzero"`
	// Reason is the stall a stalled record names, and the WaitReason of a remote-delivered or overdue-told record.
	// On an end-told or remote-ended record it is the RemoteEnd.
	Reason string `json:"reason,omitempty"`
	// Step is the reminder backoff step of a reminded record.
	Step int `json:"step,omitempty"`
	// Unread is the set of message ids a reminded record reminded about.
	Unread []int64 `json:"unread,omitempty"`
	// Of names the entry a carried record snapshots: posted for a message or inject, held for a hold.
	// A question delivered to another hub has remote-delivered.
	// A message from another hub that ended unread has undelivered.
	Of string `json:"of,omitempty"`
	// OrigAt is the time a carried entry was first recorded, and ReceiverAt the time its returned message ended unread.
	OrigAt     time.Time `json:"orig_at,omitzero"`
	ReceiverAt time.Time `json:"receiver_at,omitzero"`
	// SendingHub is the path of the hub that sent an inbound or dropped message, as it was when the message came.
	// SendingShortname is the shortname the sender of a dropped message claimed.
	SendingHub       string `json:"sending_hub,omitempty"`
	SendingShortname string `json:"sending_shortname,omitempty"`
	// SendingRepository is the repository name, owner/repo, of the hub that sent an inbound message,
	// empty when it had none.
	SendingRepository string `json:"sending_repository,omitempty"`
	// SendingID is the id the sending hub gave an inbound message.
	SendingID int64 `json:"sending_id,omitempty"`
	// ReceivingHub is the path the receiving hub of an outbound message had when the message was posted.
	// For a reply, it is the path that hub had when the answered message came.
	ReceivingHub string `json:"receiving_hub,omitempty"`
	// RemoteID is the id the receiving hub gave an outbound message.
	RemoteID int64 `json:"remote_id,omitempty"`
	// Trusted marks an inbound message from the orch of a hub this hub trusts.
	Trusted bool `json:"trusted,omitempty"`
	// RemotePosted is when the sending hub posted an inbound message.
	RemotePosted time.Time `json:"remote_posted,omitzero"`
	// DeliveredTo is the receiver the delivery of an inbound message named.
	// It never changes.
	// A reply to an inbound message from a strand it was forwarded to sets it to that message's receiver.
	DeliveredTo string `json:"delivered_to,omitempty"`
	// Answers is the id of the local message an outbound reply answers.
	Answers int64 `json:"answers,omitempty"`
	// NoticeOf is the id of the outbound message whose wait on another hub a posted notice tells of.
	NoticeOf int64 `json:"notice_of,omitempty"`
	// OverdueTold says that the sending hub of a carried snapshot's message was told of its wait.
	// On a snapshot of an outbound message it says that a notice told the sender of the wait.
	OverdueTold bool `json:"overdue_told,omitempty"`
	// Topic, Run and Fallback are the tags of a posted record, and of a carried snapshot of its message.
	Topic    string `json:"topic,omitempty"`
	Run      string `json:"run,omitempty"`
	Fallback string `json:"fallback,omitempty"`
	// TurnReply is the reply mark of a posted record, and of a carried snapshot of its message.
	TurnReply bool `json:"turn_reply,omitempty"`
	// MarkedAt is the time of a carried snapshot's last mark.
	MarkedAt time.Time `json:"marked_at,omitzero"`
	// ReceivingMachine is the machine a machine-outbound message goes to.
	ReceivingMachine string `json:"receiving_machine,omitempty"`
	// SendingMachine is the machine a machine-inbound message came from.
	SendingMachine string `json:"sending_machine,omitempty"`
	// SlackTS is the Slack timestamp of the post a machine-delivered record settles.
	SlackTS string `json:"slack_ts,omitempty"`
}

// journalDay returns the UTC day t falls on, as YYYY-MM-DD, the stem of a journal file name.
func journalDay(t time.Time) string { return t.UTC().Format(dayLayout) }

// listJournalFiles returns the day-file names in dir in ascending day order.
// A missing directory has none.
func listJournalFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("creel journal: read %s: %w", dir, err)
	}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() && journalFileName.MatchString(entry.Name()) {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}

// dayOf returns the day a journal file name stands for.
func dayOf(fileName string) string { return strings.TrimSuffix(fileName, journalSuffix) }

// journalWriter appends records to the current day's file and folds each into the pool it was opened over.
// It is not safe for concurrent use, so every call must be serialized.
type journalWriter struct {
	dir   string
	clock Clock
	pool  *pool
	// day is the day of the open file, empty when the next write must open one.
	day  string
	file *os.File
	// newest is the latest day that has a file, empty while there is none.
	newest string
	// appended counts the records append folded into the pool,
	// so a comparison of it before and after a write shows whether that write reached the pool.
	appended uint64
	// failed, once set, refuses every later write and day roll: a failed write is still on the day file's tail.
	failed error
	// writeFault, when set, is called before each line write with the day file and the line.
	// It may write part of the line before failing the write with its error.
	// It is a test seam, nil in production.
	writeFault func(file *os.File, line []byte) error
}

// openJournal prepares the writer over the pool folded from dir.
// A torn last line in the newest file is cut off, so the next append starts on a clean line.
// The day file itself is opened by the first append.
func openJournal(dir string, clock Clock, state *pool) (*journalWriter, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("creel journal: create %s: %w", dir, err)
	}
	names, err := listJournalFiles(dir)
	if err != nil {
		return nil, err
	}
	writer := &journalWriter{dir: dir, clock: clock, pool: state}
	if len(names) > 0 {
		last := names[len(names)-1]
		if err := repairTail(filepath.Join(dir, last)); err != nil {
			return nil, err
		}
		writer.newest = dayOf(last)
	}
	return writer, nil
}

// repairTail leaves the file ending on a clean line.
// A complete last line that lacks its newline gets one.
// A torn last non-blank line, with or without its newline, is cut off together with any blank lines after it.
// Only a line that fails to parse is cut, so no complete record is lost.
func repairTail(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("creel journal: read %s: %w", path, err)
	}
	lines := bytes.Split(data, []byte("\n"))
	tail := lastNonBlankLine(lines)
	if tail < 0 {
		return nil
	}
	if _, err := parseRecord(lines[tail]); err == nil {
		if tail == len(lines)-1 {
			return appendBytes(path, []byte("\n"))
		}
		return nil
	}
	cut := 0
	for _, line := range lines[:tail] {
		cut += len(line) + 1
	}
	logger.Warn("creel journal: cutting a torn last line", "file", path, "bytes", len(data)-cut)
	if err := os.Truncate(path, int64(cut)); err != nil {
		return fmt.Errorf("creel journal: cut the torn last line of %s: %w", path, err)
	}
	return nil
}

// appendBytes appends data to the existing file at path and syncs it to disk.
func appendBytes(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("creel journal: open %s: %w", path, err)
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return fmt.Errorf("creel journal: write %s: %w", path, err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return fmt.Errorf("creel journal: sync %s: %w", path, err)
	}
	return file.Close()
}

// append writes rec as one line to the current day file, synced to disk, and folds it into the pool.
// A record without a time gets the clock's now.
// When the UTC day changes, the new day file opens and retention runs before the write.
func (w *journalWriter) append(rec record) error {
	now := w.clock.Now().UTC()
	if rec.At.IsZero() {
		rec.At = now
	}
	if err := w.rollTo(now); err != nil {
		return err
	}
	if err := w.writeLine(rec); err != nil {
		return err
	}
	w.pool.apply(rec, w.day)
	w.appended++
	return nil
}

// close closes the open day file, if there is one, leaves none open, and returns the error from closing it.
func (w *journalWriter) close() error {
	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	return err
}

// writeLine appends rec as one synced line to the day file.
// A write or sync that fails leaves no partial line behind.
// Partial bytes would merge with the next append into a line the fold refuses,
// and a written but unsynced line would come back after a restart as a record the pool never applied.
// If the cut cannot be made, every later write is refused.
func (w *journalWriter) writeLine(rec record) error {
	if w.failed != nil {
		return w.failed
	}
	line, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("creel journal: encode a %s record: %w", rec.Event, err)
	}
	info, err := w.file.Stat()
	if err != nil {
		return fmt.Errorf("creel journal: stat %s: %w", w.file.Name(), err)
	}
	if err := w.writeAndSync(append(line, '\n')); err != nil {
		if cutErr := w.file.Truncate(info.Size()); cutErr != nil {
			w.failed = fmt.Errorf("creel journal: a failed write could not be cut off %s, so every later write is refused; way forward: end the creel daemon, process %d, and the next creel verb starts one that cuts a torn last line: %w",
				w.file.Name(), os.Getpid(), errors.Join(err, cutErr))
			return w.failed
		}
		return err
	}
	return nil
}

// writeAndSync writes line to the day file and syncs it.
func (w *journalWriter) writeAndSync(line []byte) error {
	if w.writeFault != nil {
		if err := w.writeFault(w.file, line); err != nil {
			return err
		}
	}
	if _, err := w.file.Write(line); err != nil {
		return fmt.Errorf("creel journal: write %s: %w", w.file.Name(), err)
	}
	if err := w.file.Sync(); err != nil {
		return fmt.Errorf("creel journal: sync %s: %w", w.file.Name(), err)
	}
	return nil
}

// rollTo opens the day file that takes the records written at now, unless it is open already.
// That is the file of now's UTC day, or the newest day file when the clock stands before its day:
// a load reads the files in day order, so a record in an older file would come before the ones it follows.
func (w *journalWriter) rollTo(now time.Time) error {
	day := max(journalDay(now), w.newest)
	if day == w.day {
		return nil
	}
	return w.rotate(now, day)
}

// rotate switches the writer to day's file, creating it if needed.
// An empty file opens with a high-water record, which carries the largest ID seen so far.
// It also applies retention.
func (w *journalWriter) rotate(now time.Time, day string) error {
	// A newer day file would leave a torn tail mid-journal, where it stops the load.
	if w.failed != nil {
		return w.failed
	}
	w.day = ""
	if err := w.close(); err != nil {
		return fmt.Errorf("creel journal: close the previous day file: %w", err)
	}
	path := filepath.Join(w.dir, day+journalSuffix)
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("creel journal: open %s: %w", path, err)
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return fmt.Errorf("creel journal: stat %s: %w", path, err)
	}
	w.file, w.day, w.newest = file, day, day
	if info.Size() == 0 {
		if err := w.writeLine(record{Event: eventHighWater, At: now, ID: w.pool.maxID}); err != nil {
			// Forgetting the day makes the next roll open it again, so the file still gets its high-water record.
			w.day = ""
			return errors.Join(err, w.close())
		}
	}
	return w.retain(now)
}

// retain carries the live state of every day file past retention into the open day file, and deletes those files.
// Each unread message, open question, queued inject and live hold is carried.
// So is a question delivered to another hub that still awaits its reply,
// and an ended message from another hub whose sending hub is not yet told.
// The carried records are synced before any deletion.
// A crash in between leaves both copies, and a load counts each id once.
// Each carried record is also applied in memory, so the log lists the carry at once.
func (w *journalWriter) retain(now time.Time) error {
	names, err := listJournalFiles(w.dir)
	if err != nil {
		return err
	}
	cutoff := journalDay(now.Add(-journalRetention))
	var old []string
	for _, name := range names {
		if dayOf(name) < cutoff {
			old = append(old, name)
		}
	}
	if len(old) == 0 {
		return nil
	}
	for _, rec := range w.pool.carryRecords(cutoff, now) {
		if err := w.writeLine(rec); err != nil {
			return err
		}
		w.pool.apply(rec, w.day)
	}
	w.pool.moveOrigins(cutoff, w.day, now)
	for _, name := range old {
		if err := os.Remove(filepath.Join(w.dir, name)); err != nil {
			logger.Warn("creel journal: could not delete a day file past retention", "file", name, "error", err)
		}
	}
	w.pool.prune(cutoff)
	return nil
}
