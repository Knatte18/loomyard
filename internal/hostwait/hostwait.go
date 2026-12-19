// hostwait.go holds the record of the machine's wait on a host, the gate that waits it out and notes outcomes,
// and the host a git remote URL reaches.

package hostwait

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/state"
)

const (
	// FirstWait is the wait on a host after a network failure when no earlier failure is still counted.
	FirstWait = 2 * time.Minute
	// LongestWait is the longest the wait on a host grows while its network failures go on.
	LongestWait = 30 * time.Minute
	// ProbeInterval is the longest a call with a probe sleeps in a standing wait before it probes the host again.
	ProbeInterval = time.Minute

	recordSuffix = ".json"
	lockSuffix   = ".lock"
)

// Record is the machine's wait on one host.
type Record struct {
	// Until is when the wait ends, zero while no wait stands.
	Until time.Time `json:"until,omitzero"`
	// WaitS is the length of the last wait in seconds, which the next network failure doubles; zero once a call succeeds.
	WaitS int `json:"wait_s,omitempty"`
	// Since is when the last wait started; the failure of a call that started before it is already counted.
	Since time.Time `json:"since,omitzero"`
}

// Gate waits out the waits on hosts kept in one directory and notes the outcome of each network call.
// Every Gate over the same directory shares its waits, as every process of the machine shares the machine's.
type Gate struct {
	// Dir holds one record per host.
	Dir string
	// Now reads the clock.
	Now func() time.Time
	// Sleep waits d.
	Sleep func(d time.Duration)
	// Cancelled, when non-nil, answers why the caller no longer waits, or nil while it still does.
	Cancelled func() error
}

// Machine returns the gate over the machine-wide records under the per-user lym state directory.
func Machine() (Gate, error) {
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return Gate{}, fmt.Errorf("hostwait: locate the per-user state directory: %w", err)
	}
	return Gate{Dir: filepath.Join(stateDir, lymdirs.HostWaitDirName), Now: time.Now, Sleep: time.Sleep}, nil
}

func (g Gate) recordPath(host string) string {
	return filepath.Join(g.Dir, url.PathEscape(host)+recordSuffix)
}

// OutlastsLimitError reports that the wait standing on Host ends past the limit a caller passed to Wait.
type OutlastsLimitError struct {
	Host string
	// Remaining is how long the standing wait still runs.
	Remaining time.Duration
}

// Error renders the host and the wait still to run.
func (e *OutlastsLimitError) Error() string {
	return fmt.Sprintf("hostwait: the machine's wait on %s runs another %s, past the longest this caller waits", e.Host, e.Remaining)
}

// Wait waits until no wait on host stands, and returns how long it waited and when it last read the record.
// It reads the record again after each sleep, since another process's failure may have lengthened the wait.
// A call that starts after the returned time may fail into a wait this call did not see, which counts it as in flight.
// A non-nil limit answers the longest the caller waits in all, asked once and only when a wait stands.
// A wait that would take the total past it is not slept: Wait returns an *OutlastsLimitError with the wait still to run.
// A nil limit waits however long the wait runs.
// A non-nil probe reports whether the host answers a short call, and runs before each sleep and before a refusal.
// The time of a probe the host does not answer counts as waited, and so against the limit.
// An answer proves the network back: Wait clears the wait for every caller of the machine and returns.
// With a probe, Wait sleeps at most ProbeInterval at a time, so a wait ends soon after the host answers again.
// A non-nil error of Cancelled ends a standing wait before its next sleep, and Wait returns that error.
// An empty host never waits.
func (g Gate) Wait(host string, limit func() time.Duration, probe func() bool) (waited time.Duration, readAt time.Time, err error) {
	if host == "" {
		return 0, g.Now(), nil
	}
	path := g.recordPath(host)
	var longest time.Duration
	limitKnown := false
	for {
		// The time is taken before the read, so a failure noted after the read never carries an earlier Since.
		readAt = g.Now()
		record, _, readErr := state.ReadJSON[Record](path, path+lockSuffix)
		if readErr != nil {
			return waited, readAt, fmt.Errorf("hostwait: read the wait on %s: %w", host, readErr)
		}
		remaining := record.Until.Sub(readAt)
		if remaining <= 0 {
			return waited, readAt, nil
		}
		if probe != nil {
			probeStarted := g.Now()
			if probe() {
				logger.Info("hostwait: the host answered a probe, so the machine's wait on it ends", "host", host)
				return waited, readAt, g.NoteSuccess(host)
			}
			probeTook := g.Now().Sub(probeStarted)
			waited += probeTook
			remaining -= probeTook
			if remaining <= 0 {
				continue
			}
		}
		if g.Cancelled != nil {
			if err := g.Cancelled(); err != nil {
				return waited, readAt, err
			}
		}
		if limit != nil {
			if !limitKnown {
				longest, limitKnown = limit(), true
			}
			if waited+remaining > longest {
				return waited, readAt, &OutlastsLimitError{Host: host, Remaining: remaining}
			}
		}
		nap := remaining
		if probe != nil {
			nap = min(remaining, ProbeInterval)
		}
		logger.Info("hostwait: waiting out the machine's wait on a host after a network failure", "host", host, "until", record.Until, "nap", nap)
		g.Sleep(nap)
		waited += nap
	}
}

// NoteNetworkFailure starts or lengthens the wait on host after a call that started at started failed to reach it.
// The first failure waits FirstWait, and each further one doubles the wait up to LongestWait.
// The failure of a call that started before the wait now standing is already counted and changes nothing.
// A record that cannot be decoded is replaced by the wait this failure starts.
// An empty host notes nothing.
func (g Gate) NoteNetworkFailure(host string, started time.Time) error {
	if host == "" {
		return nil
	}
	path := g.recordPath(host)
	err := state.UpdateJSON(path, path+lockSuffix, func(record Record, _ bool) (Record, error) {
		return afterNetworkFailure(record, started, g.Now()), nil
	})
	if errors.Is(err, state.ErrDecode) {
		logger.Warn("hostwait: the wait record of a host is unreadable, so a new one replaces it", "host", host, "error", err)
		err = state.WriteJSON(path, path+lockSuffix, afterNetworkFailure(Record{}, started, g.Now()))
	}
	if err != nil {
		return fmt.Errorf("hostwait: record the wait on %s: %w", host, err)
	}
	return nil
}

// afterNetworkFailure returns record once a call that started at started failed at now to reach its host.
func afterNetworkFailure(record Record, started, now time.Time) Record {
	if started.Before(record.Since) {
		return record
	}
	wait := FirstWait
	if record.WaitS > 0 {
		wait = min(2*time.Duration(record.WaitS)*time.Second, LongestWait)
	}
	return Record{Until: now.Add(wait), WaitS: int(wait / time.Second), Since: now}
}

// NoteSuccess clears the wait on host once a call reached it and succeeded, so its next failure waits FirstWait.
// A host with no wait to clear writes nothing, and an empty host notes nothing.
// A record that cannot be decoded is replaced by an empty one.
func (g Gate) NoteSuccess(host string) error {
	if host == "" {
		return nil
	}
	path := g.recordPath(host)
	record, _, err := state.ReadJSON[Record](path, path+lockSuffix)
	if errors.Is(err, state.ErrDecode) {
		logger.Warn("hostwait: the wait record of a host is unreadable, so an empty one replaces it", "host", host, "error", err)
		if err := state.WriteJSON(path, path+lockSuffix, Record{}); err != nil {
			return fmt.Errorf("hostwait: replace the wait on %s: %w", host, err)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("hostwait: read the wait on %s: %w", host, err)
	}
	if record.WaitS == 0 && record.Until.IsZero() {
		return nil
	}
	if err := state.UpdateJSON(path, path+lockSuffix, func(Record, bool) (Record, error) { return Record{}, nil }); err != nil {
		return fmt.Errorf("hostwait: clear the wait on %s: %w", host, err)
	}
	return nil
}

// HostOf returns the network host a git remote URL reaches, lower-cased and without its port.
// It reads a URL with a scheme and the scp-like form "[user@]host:path".
// A local path, a file URL, a loopback host and a remote-helper address "<helper>::<address>" return empty:
// no network lies between this machine and the first three, and a helper's address names no host git can read.
func HostOf(remoteURL string) string {
	var host string
	if strings.Contains(remoteURL, "://") {
		parsed, err := url.Parse(remoteURL)
		if err != nil || parsed.Scheme == "file" {
			return ""
		}
		host = parsed.Hostname()
	} else {
		before, after, found := strings.Cut(remoteURL, ":")
		// A single letter before the colon is a Windows drive, and a separator before it makes a local path.
		// A second colon straight after the first marks a remote helper.
		if !found || len(before) < 2 || strings.ContainsAny(before, `/\`) || strings.HasPrefix(after, ":") {
			return ""
		}
		host = before[strings.LastIndex(before, "@")+1:]
	}
	host = strings.ToLower(host)
	if ip := net.ParseIP(host); host == "localhost" || (ip != nil && ip.IsLoopback()) {
		return ""
	}
	return host
}
