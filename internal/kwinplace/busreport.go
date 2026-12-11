// busreport.go receives a script's report over the session bus, on a connection the running process opens for one run.

package kwinplace

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/Knatte18/loomyard/internal/logger"
)

// The object, interface and method a script sends its report to on the receiving connection.
const (
	reportObjectPath = "/org/loomyard/KWinPlace"
	reportInterface  = "org.loomyard.KWinPlace"
	reportMethod     = "Report"
)

// ReportTarget is where a script sends its whole report over the session bus once it logs its end marker.
// The zero ReportTarget sends nothing, and the report is then read from the journal alone.
type ReportTarget struct {
	// Destination is the bus name of the connection that receives the report, "" for none.
	Destination string `json:"destination"`
	// Path is the object path the report is sent to.
	Path string `json:"path"`
	// Interface is the interface of the method that receives the report.
	Interface string `json:"interface"`
	// Method is the method that receives the report as one string, its lines joined by newlines.
	Method string `json:"method"`
}

// reportTargetFor returns the target that sends a script's report to the connection named destination.
func reportTargetFor(destination string) ReportTarget {
	return ReportTarget{Destination: destination, Path: reportObjectPath, Interface: reportInterface, Method: reportMethod}
}

// reportChannel is a back channel that carries a script run's report past the journal.
type reportChannel interface {
	// Destination returns the bus name a script sends its report to.
	Destination() string
	// Lines returns the lines of the run runID received so far, in order, and whether its end marker is among them.
	Lines(runID string) ([]string, bool)
	// Close stops receiving reports.
	Close() error
}

// reportInbox collects the reports scripts send to one connection.
// It is safe for concurrent use.
type reportInbox struct {
	mu      sync.Mutex
	reports []string
}

// Report receives one script's whole report, its lines joined by newlines.
// The bus calls it; its exported name and signature are the method a script calls.
func (i *reportInbox) Report(report string) *dbus.Error {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.reports = append(i.reports, report)
	return nil
}

// lines returns the lines of the run runID among the reports received so far.
func (i *reportInbox) lines(runID string) ([]string, bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	return ReportLines([]byte(strings.Join(i.reports, "\n")), runID)
}

// sessionBusReports is a report channel over a private connection to the session bus.
type sessionBusReports struct {
	conn  *dbus.Conn
	inbox *reportInbox
}

// openSessionBusReports connects to the running session bus and exports the method a script sends its report to.
// It never starts a bus: with no session bus address to be found, it fails.
// It waits at most within for a bus that accepts the connection but does not answer, and ends with ctx.
// A connection that opens after the wait was given up on is closed at once;
// one that never opens leaves its goroutine until the process ends.
func openSessionBusReports(ctx context.Context, within time.Duration) (reportChannel, error) {
	type opened struct {
		channel reportChannel
		err     error
	}
	results := make(chan opened)
	abandoned := make(chan struct{})
	go func() {
		channel, err := dialSessionBusReports()
		select {
		case results <- opened{channel, err}:
		case <-abandoned:
			if err == nil {
				if err := channel.Close(); err != nil {
					logger.Warn("kwinplace: abandoned session bus connection not closed", "error", err)
				}
			}
		}
	}()

	timer := time.NewTimer(within)
	defer timer.Stop()
	select {
	case got := <-results:
		return got.channel, got.err
	case <-timer.C:
		close(abandoned)
		return nil, fmt.Errorf("kwinplace: the session bus did not answer within %v", within)
	case <-ctx.Done():
		close(abandoned)
		return nil, ctx.Err()
	}
}

// dialSessionBusReports opens the connection openSessionBusReports hands out, with no bound on how long a bus takes.
func dialSessionBusReports() (reportChannel, error) {
	conn, err := dbus.SessionBusPrivateNoAutoStartup()
	if err != nil {
		return nil, fmt.Errorf("kwinplace: connect to the session bus: %w", err)
	}
	// A connection from SessionBusPrivateNoAutoStartup is usable only once it has authenticated and said hello.
	if err := conn.Auth(nil); err != nil {
		return nil, errors.Join(fmt.Errorf("kwinplace: authenticate on the session bus: %w", err), conn.Close())
	}
	if err := conn.Hello(); err != nil {
		return nil, errors.Join(fmt.Errorf("kwinplace: hello on the session bus: %w", err), conn.Close())
	}
	inbox := &reportInbox{}
	if err := conn.Export(inbox, reportObjectPath, reportInterface); err != nil {
		return nil, errors.Join(fmt.Errorf("kwinplace: export the report method on the session bus: %w", err), conn.Close())
	}
	return &sessionBusReports{conn: conn, inbox: inbox}, nil
}

// Destination returns the connection's unique bus name.
func (s *sessionBusReports) Destination() string {
	return s.conn.Names()[0]
}

// Lines returns the lines of the run runID among the reports received so far.
func (s *sessionBusReports) Lines(runID string) ([]string, bool) {
	return s.inbox.lines(runID)
}

// Close closes the connection, so a script that reports later reaches no one.
func (s *sessionBusReports) Close() error {
	return s.conn.Close()
}
