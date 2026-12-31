// event.go defines one line of the event record and its JSON form.
// It also holds the record file's place in the Bolt checkout and the span reader.

package hubevents

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// The event kinds the board's writes, its intake and its replays record.
const (
	// KindBoardWrite is a committed board write: the entries it created, changed or removed.
	KindBoardWrite = "board-write"
	// KindIntakeImport is an intake import: the issue and the entry it became or was folded into.
	KindIntakeImport = "intake-import"
	// KindIntakeClose is an intake close of an issue, its reason the event's why.
	KindIntakeClose = "intake-close"
	// KindReplayLost is a local Bolt change a replay lost to origin's value.
	KindReplayLost = "replay-lost"
	// KindReplayRefused is a local Bolt change a replay refused.
	KindReplayRefused = "replay-refused"
)

// The event kinds the dobby, the stop-settling verbs, config changes and Slack posts record.
const (
	// KindRunStart is the dobby's start of a run.
	KindRunStart = "run-start"
	// KindLanding is a run's landing on its parent branch.
	KindLanding = "landing"
	// KindHalt is a run's halt.
	KindHalt = "halt"
	// KindChase is the dobby's chase of a halted run.
	KindChase = "chase"
	// KindKnockOff is a knock-off posted to the operator: a stop that waits for them.
	KindKnockOff = "knock-off"
	// KindIntakeStart is the start of an intake.
	KindIntakeStart = "intake-start"
	// KindIntakeConclusion is the end of an intake.
	// It also covers a listing that started no agent because every new issue waits for vetting.
	KindIntakeConclusion = "intake-conclusion"
	// KindTriage is the orch's triage of a bug note.
	KindTriage = "triage"
	// KindSettle is a settled stop, by a stop-settling verb or the shed driver.
	KindSettle = "settle"
	// KindConfigChange is a change of a config module.
	KindConfigChange = "config-change"
	// KindSlackPost is a post to Slack.
	KindSlackPost = "slack-post"
	// KindRunNotice is a run notice of the dobby, such as a dead driver, a usage limit or a held gate slot.
	KindRunNotice = "run-notice"
	// KindReportFlush is the dobby's batched report mail to the orch.
	KindReportFlush = "report-flush"
	// KindBoltSquash is an attempt of the dobby's daily squash of the board branch's history.
	// The line's what names the outcome, the folded groups and the old and new tips.
	KindBoltSquash = "bolt-squash"
	// KindArchiveTagExpiry is an attempt of the dobby's daily expiry of the records store's archive tags on origin.
	// The line's what names the outcome and how many tags were deleted, kept and refused.
	KindArchiveTagExpiry = "archive-tag-expiry"
	// KindActionStart is the start of the run of a board action's script.
	KindActionStart = "action-start"
	// KindActionSettle is the end of such a run: the action is done, failed or released again.
	KindActionSettle = "action-settle"
)

// KindReleaseRefused is a release whose lym failed the install probe on this machine.
// Its actor is the farm listener,
// and its what names the serial and the cause.
const KindReleaseRefused = "release-refused"

// The kinds of the web log's lines.
const (
	// KindWebSearch is a web search an agent asked its provider for;
	// the line's what is the query.
	KindWebSearch = "web-search"
	// KindWebFetch is a page fetch an agent asked its provider for;
	// the line's what is the URL.
	KindWebFetch = "web-fetch"
)

// The event classes, one per kind of run event the dobby or the driver sends the orch.
const (
	// ClassHandBack is a driver's hand-back to the run's parent, the halt the dobby reads included,
	// or the notice of a run that ended without landing, of a Sketch or dossier a run left, or of an empty landing.
	ClassHandBack = "hand-back"
	// ClassChase is a chase of the orch over a standing stall.
	ClassChase = "chase"
	// ClassRunNotice is a run notice: a dead driver, a usage limit, an API-error stall or a quiet child.
	// A held gate slot and a park on a project removed without landing are run notices too.
	ClassRunNotice = "run-notice"
	// ClassLanding is the notice of a run that landed, bar a Sketch line, a dossier line and an empty landing's line.
	ClassLanding = "landing"
	// ClassLymSettle is a stop or action lym or one of its cold agents settled alone.
	ClassLymSettle = "lym-settle"
)

// The deliveries: how an event of a class reached the orch.
const (
	// DeliveryWake is a line that reached the orch at once.
	DeliveryWake = "wake"
	// DeliveryBatched is an event left for the batched report, which lists it to the orch once per interval.
	DeliveryBatched = "batched"
)

// legacyKindKnockOff is the kind an earlier build recorded a knock-off under.
// A line holding it decodes with KindKnockOff,
// and the line itself is kept as written.
const legacyKindKnockOff = "severe-post"

// BatchableClasses returns the classes whose events may reach the orch in the batched report in place of a wake.
// A hand-back and a chase always wake the orch.
func BatchableClasses() []string {
	return []string{ClassRunNotice, ClassLanding, ClassLymSettle}
}

// ActorOperator is the actor of an event that a call with no strand made: the operator at a terminal.
const ActorOperator = "operator"

// ActorLym is the actor of an event lym's own code settled alone, with no agent and no operator.
const ActorLym = "lym"

// FileRel is the record's path relative to the Bolt checkout, as a slash path.
const FileRel = lymdirs.LymDirName + "/" + lymdirs.HubEventsDirName + "/" + lymdirs.HubEventsFileName

// FilePath returns the record's absolute path in the Bolt checkout at boltDir.
func FilePath(boltDir string) string {
	return filepath.Join(boltDir, filepath.FromSlash(FileRel))
}

// WebLogFileRel is the web log's path relative to the Bolt checkout, as a slash path.
const WebLogFileRel = lymdirs.LymDirName + "/" + lymdirs.HubEventsDirName + "/" + lymdirs.HubWebLogFileName

// ActorFromEnv returns the actor of an event this process makes for its session:
// the strand name the session carries in its environment, or ActorOperator when it carries none.
func ActorFromEnv() string {
	if strand := os.Getenv(agentname.StrandNameEnv); strand != "" {
		return strand
	}
	return ActorOperator
}

// Entry names the board entry an event concerns;
// both fields are empty for an event about no entry.
type Entry struct {
	Handle string
	Slug   string
}

// Event is one line of the hub's event record.
// Time is in UTC, and ID is unique across the hub's machines.
// Class, Beam and Delivery are set on a run event sent to the orch, and empty on any other.
// Class is its event class and Beam the worktree of the beam its run or agent serves.
// Delivery is how it reached the orch.
// Session is the provider's own id of the session a web log line's call came from, and empty on any other line.
// Unknown holds the line's keys this binary does not know, each with its raw JSON value, nil when there are none;
// encoding writes them back after the known keys, in key order.
type Event struct {
	Time     time.Time
	ID       string
	Machine  string
	Actor    string
	Entry    Entry
	Kind     string
	What     string
	Why      string
	Class    string
	Beam     string
	Delivery string
	Session  string
	Unknown  map[string]json.RawMessage
}

// eventLine is the JSON form of an Event's known keys.
type eventLine struct {
	Time     time.Time `json:"time"`
	ID       string    `json:"id"`
	Machine  string    `json:"machine"`
	Actor    string    `json:"actor"`
	Handle   string    `json:"handle,omitempty"`
	Slug     string    `json:"slug,omitempty"`
	Kind     string    `json:"kind"`
	What     string    `json:"what"`
	Why      string    `json:"why"`
	Class    string    `json:"class,omitempty"`
	Beam     string    `json:"beam,omitempty"`
	Delivery string    `json:"delivery,omitempty"`
	Session  string    `json:"session,omitempty"`
}

// knownKeys is the set of lower-cased JSON keys this binary knows;
// a decoded key outside it is kept in Unknown.
var knownKeys = func() map[string]bool {
	keys := map[string]bool{}
	lineType := reflect.TypeFor[eventLine]()
	for i := range lineType.NumField() {
		name, _, _ := strings.Cut(lineType.Field(i).Tag.Get("json"), ",")
		keys[name] = true
	}
	return keys
}()

// MarshalJSON implements json.Marshaler: the known keys, then the unknown ones in key order.
func (e Event) MarshalJSON() ([]byte, error) {
	known, err := json.Marshal(eventLine{
		Time: e.Time.UTC(), ID: e.ID, Machine: e.Machine, Actor: e.Actor,
		Handle: e.Entry.Handle, Slug: e.Entry.Slug, Kind: e.Kind, What: e.What, Why: e.Why,
		Class: e.Class, Beam: e.Beam, Delivery: e.Delivery, Session: e.Session,
	})
	if err != nil || len(e.Unknown) == 0 {
		return known, err
	}
	var buf bytes.Buffer
	buf.Write(known[:len(known)-1])
	for _, key := range slices.Sorted(maps.Keys(e.Unknown)) {
		name, err := json.Marshal(key)
		if err != nil {
			return nil, err
		}
		buf.WriteByte(',')
		buf.Write(name)
		buf.WriteByte(':')
		buf.Write(e.Unknown[key])
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// UnmarshalJSON implements json.Unmarshaler, keeping every unknown key in Unknown.
// A knock-off an earlier build recorded under its former kind reads as KindKnockOff.
func (e *Event) UnmarshalJSON(data []byte) error {
	var known eventLine
	if err := json.Unmarshal(data, &known); err != nil {
		return err
	}
	if known.Kind == legacyKindKnockOff {
		known.Kind = KindKnockOff
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(data, &all); err != nil {
		return err
	}
	*e = Event{
		Time: known.Time.UTC(), ID: known.ID, Machine: known.Machine, Actor: known.Actor,
		Entry: Entry{Handle: known.Handle, Slug: known.Slug}, Kind: known.Kind, What: known.What, Why: known.Why,
		Class: known.Class, Beam: known.Beam, Delivery: known.Delivery, Session: known.Session,
	}
	for key, value := range all {
		if knownKeys[strings.ToLower(key)] {
			continue
		}
		if e.Unknown == nil {
			e.Unknown = map[string]json.RawMessage{}
		}
		e.Unknown[key] = value
	}
	return nil
}

// line is one line of the record file, kept as it stands so a rewrite never changes a line it keeps.
// decoded is false for a line that does not decode, which no merge or prune drops.
type line struct {
	raw     []byte
	event   Event
	decoded bool
}

// parseLines splits data into its non-blank lines and decodes each one.
func parseLines(data []byte) []line {
	var lines []line
	for _, raw := range bytes.Split(data, []byte("\n")) {
		raw = bytes.TrimSpace(raw)
		if len(raw) == 0 {
			continue
		}
		parsed := line{raw: slices.Clone(raw)}
		parsed.decoded = json.Unmarshal(raw, &parsed.event) == nil
		lines = append(lines, parsed)
	}
	return lines
}

// newLine encodes event as a line.
func newLine(event Event) (line, error) {
	raw, err := json.Marshal(event)
	if err != nil {
		return line{}, err
	}
	return line{raw: raw, event: event, decoded: true}, nil
}

// encodeLines joins lines into the record file's bytes, each line ending in a newline.
func encodeLines(lines []line) []byte {
	var buf bytes.Buffer
	for _, l := range lines {
		buf.Write(l.raw)
		buf.WriteByte('\n')
	}
	return buf.Bytes()
}

// sortLines orders lines by time and then id, the lines that do not decode first in the order they stood.
func sortLines(lines []line) {
	slices.SortStableFunc(lines, func(a, b line) int {
		if a.decoded != b.decoded {
			if a.decoded {
				return 1
			}
			return -1
		}
		if !a.decoded {
			return 0
		}
		if c := a.event.Time.Compare(b.event.Time); c != 0 {
			return c
		}
		return strings.Compare(a.event.ID, b.event.ID)
	})
}

// readLines reads the record file at path, none when it is absent.
func readLines(path string) ([]byte, []line, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	return data, parseLines(data), nil
}

// Span is the part of the record a reader asked for.
// Start is the time of the record's earliest line, zero for an empty record,
// so a reader can tell when a span reaches back past what the record still holds.
type Span struct {
	Events []Event
	Start  time.Time
}

// ReadSpan reads the events of the record in the Bolt checkout at boltDir whose time is at or after since, in time order.
// An absent record reads as empty,
// and a line that does not decode is skipped.
func ReadSpan(boltDir string, since time.Time) (Span, error) {
	_, lines, err := readLines(FilePath(boltDir))
	if err != nil {
		return Span{}, err
	}
	sortLines(lines)
	var span Span
	for _, l := range lines {
		if !l.decoded {
			continue
		}
		if span.Start.IsZero() {
			span.Start = l.event.Time
		}
		if !l.event.Time.Before(since) {
			span.Events = append(span.Events, l.event)
		}
	}
	return span, nil
}
