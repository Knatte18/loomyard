// hold.go holds callers while a pause covers them:
// the shared wait at entry, and the network gate that holds network calls and marks the ones in flight.
// That gate is installed for the process or carried on a context.

package pauserecord

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
)

const (
	// holdPollFloor is the first wake delay of a hold, and the delay it returns to when the covering entry changes.
	holdPollFloor = time.Second
	// holdPollCeiling is the longest wake delay of a hold while the covering entry is unchanged.
	holdPollCeiling = 5 * time.Second
	// netDirName is the directory beside the record that holds the in-flight network operation markers.
	netDirName = "net"
	// waitingDirName is the directory beside the record that holds the markers of calls waiting at the gate.
	waitingDirName = "waiting"
)

const (
	// RunProcessEnv is the environment variable that marks a process, and every process it starts, as a run's own.
	// A pause holds the network calls of such a process.
	RunProcessEnv = "LYM_RUN_PROCESS"
	// RunProcessMarked is the value a run command sets RunProcessEnv to; any non-empty value marks the process.
	RunProcessMarked = "1"
)

// Waiter holds the seams of a wait; its zero value waits on real timers and writes to stderr.
type Waiter struct {
	// Notify receives each line a wait writes; nil writes the line to stderr.
	Notify func(line string)
	// NotifyChanges makes the wait write a new line each time the line for the covering entry changes.
	NotifyChanges bool
	// Sleep waits d or until ctx ends; nil waits on a timer.
	Sleep func(ctx context.Context, d time.Duration) error
	// SlugEntryExempt, while it reports true, lets a slug entry pass so that only a hub entry holds the wait.
	// It serves a caller whose run holds a parent lock.
	SlugEntryExempt func() bool
	// ExemptEntry, when it accepts a live entry, lets that entry pass whatever it covers;
	// any entry it rejects holds the wait as usual.
	// It serves a caller that owns one pause entry and must still reach origin while it stands.
	ExemptEntry func(Entry) bool
}

// covering returns the oldest live entry of record that holds slug once the waiter's exemptions are applied.
func (w Waiter) covering(record Record, slug string) (Entry, bool) {
	coveredSlug := slug
	if w.SlugEntryExempt != nil && w.SlugEntryExempt() {
		coveredSlug = ""
	}
	if w.ExemptEntry != nil {
		var holding []Entry
		for _, live := range record.Live {
			if !w.ExemptEntry(live) {
				holding = append(holding, live)
			}
		}
		record.Live = holding
	}
	return record.Covering(coveredSlug)
}

// WaitUncovered returns once no live entry in the record at path covers slug, and at once when none does.
// It writes one line through the waiter when it starts waiting, and later ones only under w.NotifyChanges.
// It polls with a delay doubling from one second to five while the covering entry is unchanged.
// It has no deadline of its own; it returns the context's error when ctx ends.
// An unreadable record holds nothing: the wait writes one line naming the path and the error, then returns nil.
func WaitUncovered(ctx context.Context, path, slug string, w Waiter) error {
	notify := w.Notify
	if notify == nil {
		notify = func(line string) { fmt.Fprintln(os.Stderr, line) }
	}
	sleep := w.Sleep
	if sleep == nil {
		sleep = sleepOnTimer
	}

	delay := holdPollFloor
	var held Entry
	written := ""
	waiting := false
	for {
		record, err := Read(path)
		if err != nil {
			notify(fmt.Sprintf("lym: pause record unreadable, not holding: %v", err))
			return nil
		}
		entry, covered := w.covering(record, slug)
		if !covered {
			return nil
		}
		if line := heldLine(entry); !waiting || w.NotifyChanges && line != written {
			notify(line)
			written = line
		}
		switch {
		case !waiting:
			waiting = true
		case entry.Scope != held.Scope || !entry.PausedAt.Equal(held.PausedAt):
			delay = holdPollFloor
		default:
			delay = min(delay*2, holdPollCeiling)
		}
		held = entry
		if err := sleep(ctx, delay); err != nil {
			return err
		}
	}
}

// heldLine renders the line a wait writes for its covering entry, naming the pause and the resume that lifts it.
// An entry carrying BoltHoldCaller names the adopt and its machine instead, even when it carries a hold reason.
// With no hold reason it names no resume;
// with one, it names the reason and the resume of its slug that is still owed once the adopt's hold clears.
// Any other entry carrying a hold reason names the reason and only the resume of its slug.
// A plain pause that lym set names lym's own reason.
func heldLine(entry Entry) string {
	if entry.Caller == BoltHoldCaller {
		since := entry.PausedAt.Format(time.RFC3339)
		if entry.HoldReason != "" {
			return fmt.Sprintf("lym: held by an adopt on machine %s since %s (held for: %s); it continues after that adopt's hold clears and then \"lym tender resume %s\"",
				holdMachineName(entry), since, entry.HoldReason, entry.Scope)
		}
		return fmt.Sprintf("lym: held by an adopt on machine %s since %s; it continues after that adopt's hold clears",
			holdMachineName(entry), since)
	}
	if entry.HoldReason != "" {
		return fmt.Sprintf("lym: held by a hold of %s since %s: %s; it continues after \"lym tender resume %s\"",
			entry.Scope, entry.PausedAt.Format(time.RFC3339), entry.HoldReason, entry.Scope)
	}
	pause, resume := "a hub-wide pause", `"lym tender resume"`
	if entry.Scope != ScopeHub {
		pause = fmt.Sprintf("the pause of %s", entry.Scope)
		resume += fmt.Sprintf(` or "lym tender resume %s"`, entry.Scope)
	}
	since := entry.PausedAt.Format(time.RFC3339)
	if entry.LymReason != "" {
		since += " (" + entry.LymReason + ")"
	}
	return fmt.Sprintf("lym: held by %s since %s; it continues after %s", pause, since, resume)
}

// sleepOnTimer waits d on a timer, or until ctx ends.
func sleepOnTimer(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// NetOp is the marker of one network operation in flight.
// An operation named remote-refs marks a lock hold:
// it lasts from before the lock is taken until its release, and covers the git calls and retries made under it.
type NetOp struct {
	PID       int    `json:"pid"`
	StartTime string `json:"start_time"`
	Slug      string `json:"slug"`
	Strand    string `json:"strand"`
	Op        string `json:"op"`
	// UnderParentLock reports whether the process held its slug's parent lock when the operation began.
	UnderParentLock bool      `json:"under_parent_lock"`
	StartedAt       time.Time `json:"started_at"`
}

// NetDir returns the directory of network operation markers beside the record.
func NetDir(recordPath string) string {
	return filepath.Join(filepath.Dir(recordPath), netDirName)
}

// ListNetOps lists the operation markers beside the record.
// A marker whose process alive reports dead is removed and skipped, so the result holds only operations in flight.
func ListNetOps(recordPath string, alive func(pid int, startTime string) bool) ([]NetOp, error) {
	dir := NetDir(recordPath)
	ops, err := listLiveMarkers(dir, alive, func(op NetOp) (int, string) { return op.PID, op.StartTime })
	if err != nil {
		return nil, fmt.Errorf("list network operations in %s: %w", dir, err)
	}
	return ops, nil
}

// WaitingMarker is the marker of one network call that is waiting at the gate for a pause to lift.
// It records only what the gate waits on: the process and the slug the wait is judged by.
type WaitingMarker struct {
	PID       int    `json:"pid"`
	StartTime string `json:"start_time"`
	Slug      string `json:"slug"`
}

// WaitingDir returns the directory of waiting markers beside the record.
// It sits beside the in-flight marker directory, never inside it.
// Reading that directory therefore never lists a waiting marker.
func WaitingDir(recordPath string) string {
	return filepath.Join(filepath.Dir(recordPath), waitingDirName)
}

// ListWaiting lists the waiting markers beside the record.
// A marker whose process alive reports dead is removed and skipped, so the result holds only calls waiting now.
func ListWaiting(recordPath string, alive func(pid int, startTime string) bool) ([]WaitingMarker, error) {
	dir := WaitingDir(recordPath)
	markers, err := listLiveMarkers(dir, alive, func(marker WaitingMarker) (int, string) { return marker.PID, marker.StartTime })
	if err != nil {
		return nil, fmt.Errorf("list waiting network calls in %s: %w", dir, err)
	}
	return markers, nil
}

// listLiveMarkers decodes the marker files in dir into T.
// It removes and skips a marker whose process identity reports dead, and skips a file that does not decode.
// A missing directory lists nothing.
func listLiveMarkers[T any](dir string, alive func(pid int, startTime string) bool, identity func(T) (int, string)) ([]T, error) {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var markers []T
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		markerPath := filepath.Join(dir, entry.Name())
		data, err := os.ReadFile(markerPath)
		if err != nil {
			continue
		}
		var marker T
		if err := json.Unmarshal(data, &marker); err != nil {
			continue
		}
		if pid, startTime := identity(marker); !alive(pid, startTime) {
			os.Remove(markerPath)
			continue
		}
		markers = append(markers, marker)
	}
	return markers, nil
}

// Gate is the process-wide hold that network calls go through.
type Gate struct {
	// Geometry names the record and the process's pair slug.
	Geometry Geometry
	// Strand is the process's strand name, empty outside a strand.
	Strand string
	// PID and StartTime identify the process, so a marker of a dead process is told from a live one.
	PID       int
	StartTime string
	// HoldsParentLock reports whether the process holds slug's parent lock; nil means it never does.
	HoldsParentLock func(slug string) bool
	// Notify and Sleep are the Waiter seams of the waits the gate makes.
	Notify func(line string)
	Sleep  func(ctx context.Context, d time.Duration) error
	// Now is the clock NetworkContext measures the time it held a call on; nil means time.Now.
	Now func() time.Time
	// ExemptScope and ExemptPausedAt name the one live entry the gate lets pass; both zero means no entry passes.
	ExemptScope    string
	ExemptPausedAt time.Time
	// ExemptAll lets every live entry pass, for a process that runs an operator's verb rather than a run's own work.
	ExemptAll bool
	// Defer makes a call that finds a live entry covering the process hand off to the deferral SetGateDeferral stored, before any wait.
	Defer bool
}

var (
	installedGate  atomic.Pointer[Gate]
	gateDeferral   atomic.Pointer[func()]
	netOpCounter   atomic.Int64
	waitingCounter atomic.Int64
	admissions     atomic.Int64
)

// SetGateDeferral stores the function a deferring gate calls when a live entry covers its process, and returns the function that restores the previous one.
// The function is a process's exit and does not return;
// when none is stored, or it returns, the gate waits as it does without Defer.
func SetGateDeferral(onCovered func()) (restore func()) {
	var stored *func()
	if onCovered != nil {
		stored = &onCovered
	}
	previous := gateDeferral.Swap(stored)
	return func() { gateDeferral.Store(previous) }
}

// GateCovered reports whether a live entry covers the installed gate's process right now.
// It applies the same exemptions as the gate's waits.
// It reports false with no gate installed or an unreadable record.
func GateCovered() bool {
	return GateCoveredContext(context.Background())
}

// GateCoveredContext reports whether a live entry covers, right now, the gate ctx carries, or else the installed gate.
// It applies the same exemptions as the gate's waits.
// It reports false with neither gate or an unreadable record.
func GateCoveredContext(ctx context.Context) bool {
	gate, _, _ := gateFor(ctx)
	return gate != nil && gate.covered()
}

// covered reports whether a live entry covers the gate's slug right now, with the gate's exemptions applied.
// It reports false over an unreadable record.
func (g *Gate) covered() bool {
	record, err := Read(g.Geometry.RecordPath)
	if err != nil {
		return false
	}
	_, covered := g.waiter(nil).covering(record, g.Geometry.Slug)
	return covered
}

// carriedGate is a gate a context carries, with the admissions that stand on it.
type carriedGate struct {
	gate Gate
	// wait is the context the gate was carried on; a wait at the gate ends when it ends.
	wait       context.Context
	admissions atomic.Int64
}

// carriedGateKey is the context key of a carried gate.
type carriedGateKey struct{}

// WithGate returns a copy of ctx that carries g as the network gate of every call made under it.
// It serves work that shares a process whose installed gate is not its own, if it has one at all.
// A pass a long-lived host runs on a goroutine of its own is such work.
// A call under the returned context waits at g and is marked in flight under g's slug, whatever gate is installed.
// Its wait ends when ctx ends, and the call then fails with ctx's error.
// An admission taken under the returned context passes only the calls made under it, never the rest of the process,
// and an admission of the process passes none of them.
func WithGate(ctx context.Context, g Gate) context.Context {
	return context.WithValue(ctx, carriedGateKey{}, &carriedGate{gate: g, wait: ctx})
}

// gateFor returns the gate a call under ctx goes through, the context its wait ends with and its admissions.
// A gate ctx carries comes first.
// Otherwise it is the installed gate, whose wait never ends, with the process's admissions.
// That gate is nil when none is installed.
func gateFor(ctx context.Context) (gate *Gate, wait context.Context, admitted *atomic.Int64) {
	if carried, ok := ctx.Value(carriedGateKey{}).(*carriedGate); ok {
		return &carried.gate, carried.wait, &carried.admissions
	}
	return installedGate.Load(), context.Background(), &admissions
}

// waiter returns the Waiter that applies this gate's exemptions;
// onSleep, when non-nil, runs before every sleep of a wait.
func (g *Gate) waiter(onSleep func()) Waiter {
	slug := g.Geometry.Slug
	sleep := g.Sleep
	if sleep == nil {
		sleep = sleepOnTimer
	}
	waiter := Waiter{
		Notify: g.Notify,
		Sleep: func(ctx context.Context, d time.Duration) error {
			if onSleep != nil {
				onSleep()
			}
			return sleep(ctx, d)
		},
		SlugEntryExempt: func() bool { return g.HoldsParentLock != nil && g.HoldsParentLock(slug) },
	}
	switch {
	case g.ExemptAll:
		waiter.ExemptEntry = func(Entry) bool { return true }
	case g.ExemptScope != "":
		exemptScope, exemptPausedAt := g.ExemptScope, g.ExemptPausedAt
		waiter.ExemptEntry = func(entry Entry) bool {
			return entry.Scope == exemptScope && entry.PausedAt.Equal(exemptPausedAt)
		}
	}
	return waiter
}

// InstallGate stores g as the process's network gate and returns a function that reinstates the previous one.
func InstallGate(g Gate) (restore func()) {
	previous := installedGate.Swap(&g)
	return func() { installedGate.Store(previous) }
}

// SetGateSlug replaces the installed gate's slug, for a process that runs in the prime on behalf of one pair.
// It does nothing when no gate is installed.
func SetGateSlug(slug string) {
	for {
		current := installedGate.Load()
		if current == nil {
			return
		}
		updated := *current
		updated.Geometry.Slug = slug
		if installedGate.CompareAndSwap(current, &updated) {
			return
		}
	}
}

// SetGateExempt replaces the installed gate's exempt entry with the one of scope paused at pausedAt.
// It serves a process that owns that entry and must still reach origin while it stands.
// It does nothing when no gate is installed, and returns the function that restores the previous exempt entry.
func SetGateExempt(scope string, pausedAt time.Time) (restore func()) {
	previous := replaceGateExempt(scope, pausedAt)
	return func() { replaceGateExempt(previous.scope, previous.pausedAt) }
}

// SetGateExemptAll makes the installed gate let every live entry pass.
// It serves an explicit operator verb that runs in a process a pause would otherwise hold, such as one an agent starts.
// It returns the function that restores the previous setting.
// It does nothing when no gate is installed.
// The exemption stays in this process: a child installs its own gate.
func SetGateExemptAll() (restore func()) {
	previous := replaceGateExemptAll(true)
	return func() { replaceGateExemptAll(previous) }
}

// GateExemptsAll reports whether the installed gate lets every live entry pass; it is false with no gate installed.
// A parent reads it to hand its exemption to a child, which installs its own gate.
func GateExemptsAll() bool {
	current := installedGate.Load()
	return current != nil && current.ExemptAll
}

// replaceGateExemptAll sets ExemptAll on the current gate and returns the value it replaced;
// it replaces nothing when no gate is installed.
func replaceGateExemptAll(exemptAll bool) bool {
	for {
		current := installedGate.Load()
		if current == nil {
			return false
		}
		updated := *current
		updated.ExemptAll = exemptAll
		if installedGate.CompareAndSwap(current, &updated) {
			return current.ExemptAll
		}
	}
}

// gateExempt is the exempt entry a gate carries.
type gateExempt struct {
	scope    string
	pausedAt time.Time
}

// replaceGateExempt installs the exempt entry on the current gate and returns the one it replaced;
// it replaces nothing when no gate is installed.
func replaceGateExempt(scope string, pausedAt time.Time) gateExempt {
	for {
		current := installedGate.Load()
		if current == nil {
			return gateExempt{}
		}
		updated := *current
		updated.ExemptScope = scope
		updated.ExemptPausedAt = pausedAt
		if installedGate.CompareAndSwap(current, &updated) {
			return gateExempt{scope: current.ExemptScope, pausedAt: current.ExemptPausedAt}
		}
	}
}

// NetworkContext waits while a pause covers the call, at the gate ctx carries or else at the installed gate.
// It then marks an operation op in flight under that gate's slug and returns the function that clears the mark.
// While it waits it keeps a waiting marker under WaitingDir.
// The marker is removed as soon as the wait returns, before the in-flight marker is written.
// It returns held, the time from entry until the wait returned, which is zero unless the wait slept at least once.
// With no gate carried or installed it returns zero and a no-op at once.
// While an admission stands on the call's gate, it marks the operation without waiting.
// A wait at a carried gate ends when the context the gate was carried on ends:
// the call then returns that context's error, a no-op and no mark, and must not go ahead.
// A wait at the installed gate never ends that way.
// A marker it cannot write is skipped.
func NetworkContext(ctx context.Context, op string) (held time.Duration, done func(), err error) {
	gate, wait, admitted := gateFor(ctx)
	if gate == nil {
		return 0, func() {}, nil
	}
	if admitted.Load() > 0 {
		return 0, markInFlight(gate, op), nil
	}
	now := gate.Now
	if now == nil {
		now = time.Now
	}
	slug := gate.Geometry.Slug
	slept := false
	waiter := gate.waiter(func() { slept = true })
	if gate.Defer && gate.covered() {
		if deferral := gateDeferral.Load(); deferral != nil {
			(*deferral)()
		}
	}
	entered := now()
	waiting := WaitingMarker{PID: gate.PID, StartTime: gate.StartTime, Slug: slug}
	waitingPath := filepath.Join(WaitingDir(gate.Geometry.RecordPath), fmt.Sprintf("%d-%d.json", gate.PID, waitingCounter.Add(1)))
	if err := writeMarker(waitingPath, waiting); err != nil {
		waitingPath = ""
	}
	waitErr := WaitUncovered(wait, gate.Geometry.RecordPath, slug, waiter)
	if waitingPath != "" {
		os.Remove(waitingPath)
	}
	if waitErr != nil {
		return 0, func() {}, waitErr
	}
	if slept {
		held = now().Sub(entered)
	}
	return held, markInFlight(gate, op), nil
}

// Admit waits at the installed gate and marks op in flight, then admits the process until the returned release runs.
// While an admission stands, every network call of the process passes the gate at once, still marked in flight;
// the pass-through is process-wide for the length of the admission,
// so a call on another goroutine or in another repository passes too.
// A call under a context that carries a gate of its own is not passed by it.
// It serves a caller that takes a lock other processes wait on and makes network calls under it:
// admitted before it takes the lock, the holder is never held by a pause while it holds the lock,
// and a pause that starts meanwhile reads its calls in flight.
// With no gate installed it waits for nothing and marks nothing.
func Admit(op string) (release func()) {
	// The background context carries no gate, and the installed gate's wait never ends, so no error comes back.
	release, _ = AdmitContext(context.Background(), op)
	return release
}

// AdmitContext waits at the gate ctx carries, or else at the installed gate, and marks op in flight.
// It then admits the calls of that gate until the returned release runs.
// While an admission stands, every network call through that gate passes at once, still marked in flight.
// An admission on a carried gate passes only the calls under a context that carries that gate;
// one on the installed gate passes every call of the process that carries no gate of its own.
// It serves a caller that takes a lock other processes wait on and makes network calls under it:
// admitted before it takes the lock, the holder is never held by a pause while it holds the lock,
// and a pause that starts meanwhile reads its calls in flight.
// A wait that a carried gate's context ends returns that context's error, with nothing admitted or marked.
// With no gate carried or installed it waits for nothing and marks nothing.
func AdmitContext(ctx context.Context, op string) (release func(), err error) {
	_, done, err := NetworkContext(ctx, op)
	if err != nil {
		return nil, err
	}
	_, _, admitted := gateFor(ctx)
	admitted.Add(1)
	return func() {
		admitted.Add(-1)
		done()
	}, nil
}

// markInFlight writes the in-flight marker of op for the gate's process and returns the function that removes it;
// a marker it cannot write is skipped.
func markInFlight(gate *Gate, op string) (done func()) {
	slug := gate.Geometry.Slug
	marker := NetOp{
		PID:             gate.PID,
		StartTime:       gate.StartTime,
		Slug:            slug,
		Strand:          gate.Strand,
		Op:              op,
		UnderParentLock: gate.HoldsParentLock != nil && gate.HoldsParentLock(slug),
		StartedAt:       time.Now(),
	}
	markerPath := filepath.Join(NetDir(gate.Geometry.RecordPath), fmt.Sprintf("%d-%d.json", gate.PID, netOpCounter.Add(1)))
	if err := writeMarker(markerPath, marker); err != nil {
		return func() {}
	}
	return func() { os.Remove(markerPath) }
}

// writeMarker writes the marker to path, creating its directory.
func writeMarker(path string, marker any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(marker)
	if err != nil {
		return err
	}
	return writeAtomically(path, data)
}

// writeAtomically writes data to a temp file beside path and renames it over path.
func writeAtomically(path string, data []byte) error {
	temp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return fmt.Errorf("create temp file for %s: %w", path, err)
	}
	tempPath := temp.Name()
	_, writeErr := temp.Write(data)
	closeErr := temp.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		os.Remove(tempPath)
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := os.Rename(tempPath, path); err != nil {
		os.Remove(tempPath)
		return fmt.Errorf("replace %s: %w", path, err)
	}
	return nil
}
