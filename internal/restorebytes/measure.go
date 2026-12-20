// measure.go runs one restore behind an in-process proxy and sums what it sent.

package restorebytes

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"os/exec"
	"slices"
	"time"

	"github.com/Knatte18/tenter/tenter"

	"github.com/Knatte18/loomyard/internal/logger"
)

// Request is one measurement: the checkout, the restore command, what the restore's start adds and how it is confined.
type Request struct {
	// Dir is the checkout the restore runs in, an absolute path; the restore writes its output there.
	Dir string
	// Restore is the restore command's argument list.
	Restore []string
	// Settings are the variables the restore gets over the policy's environment, such as its language's cache places.
	Settings map[string]string
	// Policy is the tenter policy whose environment, untrusted ports and hosts and budgets the measurement takes.
	Policy tenter.Policy
	// Home is the user's home directory, which the `~` of the policy's environment names.
	Home string
	// RunDir is an existing directory of the measurement's own, which the restore may write.
	RunDir string
	// TempDir is an existing directory the restore takes as its temp directory and may write.
	TempDir string
	// EventsPath is the file the proxy's events go to, created by the measurement.
	// It lies in no directory the restore may write, so the restore cannot change what it is measured by.
	EventsPath string
	// Stage answers the argument list of the process that confines itself and then runs restore.
	// It is handed the proxy's port and the directories the restore may write.
	Stage func(port int, writable, restore []string) []string
	// Output takes the restore's standard output and standard error.
	Output io.Writer
}

// Report is what one measurement found.
type Report struct {
	Summary
	// SessionBudget is the policy's session_bytes budget, or nil when it sets none.
	SessionBudget *int64
	// RestoreErr is the restore's failure, or nil when it exited 0.
	RestoreErr error
}

// Measure runs req's restore through req's stage behind an in-process proxy and answers what the proxy saw.
// The proxy listens on an ephemeral port of 127.0.0.1 and counts against the policy's budgets in log mode.
// A restore that fails is reported in the Report, with what it sent.
// It fails when the proxy cannot listen, the events cannot be written or read, or the stage cannot start.
func Measure(ctx context.Context, req Request) (Report, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return Report{}, fmt.Errorf("restorebytes: listen for the proxy on loopback: %w", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	events, err := os.Create(req.EventsPath)
	if err != nil {
		_ = listener.Close()
		return Report{}, fmt.Errorf("restorebytes: create the events file: %w", err)
	}
	defer events.Close()
	untrusted := req.Policy.Network.Proxy.Untrusted
	writer := tenter.NewEventWriter(events, time.Now, "")
	if err := writer.Start(tenter.NetworkAccessProxy, tenter.UntrustedModeLog, untrusted.Ports); err != nil {
		_ = listener.Close()
		return Report{}, fmt.Errorf("restorebytes: write the proxy's start event: %w", err)
	}
	var hosts *tenter.ProxyHostList
	if untrusted.Hosts != nil {
		hosts = tenter.NewProxyHostList(untrusted.Hosts, false)
	}
	budgets := tenter.ProxyBudgets{
		HostBytes:    untrusted.Budgets.HostBytes,
		SessionBytes: untrusted.Budgets.SessionBytes,
		NewHosts:     untrusted.Budgets.NewHosts,
	}
	server := tenter.NewProxyServer(listener, tenter.ProxyConfig{
		Ports:   untrusted.Ports,
		Hosts:   hosts,
		Network: tenter.SystemProxyNetwork(),
		Events:  writer,
		Budget:  tenter.NewBudgetCounter(budgets, nil, writer),
		Clock:   time.Now,
	})
	served := make(chan error, 1)
	go func() { served <- server.Serve() }()

	restoreErr, startErr := runStage(ctx, req, port)
	server.Shutdown()
	if err := errors.Join(startErr, <-served, writer.Failure()); err != nil {
		return Report{}, fmt.Errorf("restorebytes: measure the restore: %w", err)
	}
	if _, err := events.Seek(0, io.SeekStart); err != nil {
		return Report{}, fmt.Errorf("restorebytes: rewind the events file: %w", err)
	}
	summary, err := SummarizeEvents(events)
	if err != nil {
		return Report{}, err
	}
	return Report{Summary: summary, SessionBudget: untrusted.Budgets.SessionBytes, RestoreErr: restoreErr}, nil
}

// runStage runs req's stage with the restore's environment, the proxy at port.
// It answers the restore's failure apart from a failure to prepare or start the stage.
func runStage(ctx context.Context, req Request, port int) (restoreErr, startErr error) {
	network := req.Policy.Network
	proxy := *network.Proxy
	proxy.Port = port
	network.Proxy = &proxy
	environ := tenter.ProgramEnvironment(os.Environ(), tenter.ExpandEnvSet(req.Policy.Env, tenter.GrantPlaces{Home: req.Home}), network)
	for _, name := range slices.Sorted(maps.Keys(req.Settings)) {
		environ = append(environ, name+"="+req.Settings[name])
	}
	environ = append(environ, "TMPDIR="+req.TempDir)

	argv := req.Stage(port, []string{req.Dir, req.RunDir, req.TempDir}, req.Restore)
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = req.Dir
	cmd.Env = environ
	cmd.Stdout = req.Output
	cmd.Stderr = req.Output
	logger.Info("restorebytes: start the confined restore", "argv", argv, "dir", req.Dir)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start the confined restore: %w", err)
	}
	err := cmd.Wait()
	logger.Info("restorebytes: the confined restore ended", "err", err)
	if err != nil {
		return fmt.Errorf("the confined restore %q: %w", req.Restore, err), nil
	}
	return nil, nil
}
