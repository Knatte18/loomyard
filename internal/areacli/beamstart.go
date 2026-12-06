// beamstart.go runs `lym beam start` over an area hub from a host shell.
// It starts the area, has the supervisor run the start inside it, waits for that start to end and relays its envelope.

package areacli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/proc"
)

// The bounds of a host's wait on a beam start inside the area.
const (
	// beamStartFirstPoll is the wait before the first look at whether the start has ended.
	beamStartFirstPoll = time.Second
	// beamStartMaxPoll is the longest wait between two looks, which the wait doubles to while the start runs.
	beamStartMaxPoll = 4 * time.Second
	// maxEnvelopeBytes bounds the read of the start's output file, which a process inside the area writes.
	maxEnvelopeBytes = 1 << 20
)

// beamStartOutputWayForward is the way past a beam start inside the area that left no envelope.
const beamStartOutputWayForward = "way forward: run `lym reed attach` from a host shell, then `lym beam start` in a pane, which shows the failure"

// supervisorRestartWayForward is the way past a supervisor that runs an older binary than the one asking.
const supervisorRestartWayForward = "way forward: run `lym area stop`, then `lym area start`, from a host shell"

// BeamStartFromHost runs `lym beam start` inside the area of the area hub that holds the invocation's working directory.
// The start names slug, or with all every beam this machine owns.
// ran is false, and nothing runs, off Linux, inside the area of that hub, and where no area hub holds the directory.
// It refuses from inside another area, and over a hub whose area is not on.
// Otherwise it starts the area as `lym area start` does, reading nothing under the hub but the area switch.
// It then has the supervisor start the beam start in the worktree that holds the directory, and waits for it to end.
// It writes the start's envelope to out and answers 0 when that envelope reports success, else 1.
func BeamStartFromHost(ctx context.Context, out io.Writer, slug string, all bool) (exitCode int, ran bool, err error) {
	if runtime.GOOS != "linux" {
		return 0, false, nil
	}
	insideKey, inside, err := selfArea()
	if err != nil {
		return 1, true, err
	}
	// A working directory that does not resolve lies under no area hub this start can serve.
	cwd, err := canonicalCwd(ctx)
	if err != nil {
		return 0, false, nil
	}
	hubPath, found, err := findAreaHub(cwd, insideKey)
	switch {
	case err != nil:
		return 1, true, err
	case !found:
		return 0, false, nil
	case inside:
		return 1, true, HubRefusal(hubPath)
	}
	configDir, err := lymConfigDir()
	if err != nil {
		return 1, true, err
	}
	on, err := areaengine.AreaOn(configDir, hubPath)
	if err != nil {
		return 1, true, err
	}
	if !on {
		return 1, true, HubRefusal(hubPath)
	}
	exitCode, err = beamStartInArea(out, hubPath, cwd, slug, all)
	return exitCode, true, err
}

// beamStartInArea starts the area of the hub at hubPath and has its supervisor start the beam start.
// The start runs in the worktree that holds canonicalCwd.
// It waits for that start to end, writes its envelope to out and answers its exit code.
func beamStartInArea(out io.Writer, hubPath, canonicalCwd, slug string, all bool) (int, error) {
	worktree, err := worktreeHolding(hubPath, canonicalCwd)
	if err != nil {
		return 1, err
	}
	if err := start(hubPath); err != nil {
		return 1, err
	}
	p, err := placesOf(hubPath)
	if err != nil {
		return 1, err
	}
	req := areaengine.Request{Verb: areaengine.VerbBeamStart, Worktree: worktree, Argument: slug, Timeout: bootAnswerTimeout}
	if all {
		req.Action = areaengine.BeamStartAll
	}
	client, err := areaengine.Dial(p.stateDir)
	if err != nil {
		return 1, err
	}
	defer client.Close()
	answer, err := client.Call(req)
	if err != nil {
		return 1, err
	}
	if !answer.OK {
		return 1, errors.New(answer.Refusal)
	}
	if answer.Output == "" {
		return 1, fmt.Errorf("area: the supervisor started the beam start but named no output file, so it predates this binary; %s", supervisorRestartWayForward)
	}
	awaitProcessEnd(answer.PID)
	return relayEnvelope(out, hubPath, filepath.Join(hubPath, answer.Output))
}

// awaitProcessEnd waits until the process pid has ended, looking at most once a second and less often while it runs.
// A process that holds the pid with another start time counts as the end.
func awaitProcessEnd(pid int) {
	started, running := proc.StartTime(pid)
	for wait := beamStartFirstPoll; running; wait = min(2*wait, beamStartMaxPoll) {
		time.Sleep(wait)
		var now string
		now, running = proc.StartTime(pid)
		running = running && now == started
	}
}

// readEnd reads file's last limit bytes, or all of it when it is shorter.
func readEnd(file *os.File, limit int64) ([]byte, error) {
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if _, err := file.Seek(max(0, info.Size()-limit), io.SeekStart); err != nil {
		return nil, err
	}
	return io.ReadAll(io.LimitReader(file, limit))
}

// relayEnvelope writes the envelope a beam start left in the file at path, under the hub at hubPath, to out.
// The envelope is the file's last line.
// It answers 0 for an envelope that reports success and 1 for any other.
// A file that is gone, is no regular file or holds no envelope fails, naming the way forward.
func relayEnvelope(out io.Writer, hubPath, path string) (int, error) {
	file, err := areaengine.OpenRegularBeneath(hubPath, path)
	if err != nil {
		return 1, fmt.Errorf("area: read the output of the beam start inside the area: %w; %s", err, beamStartOutputWayForward)
	}
	defer file.Close()
	data, err := readEnd(file, maxEnvelopeBytes)
	if err != nil {
		return 1, fmt.Errorf("area: read the output of the beam start inside the area: %w; %s", err, beamStartOutputWayForward)
	}
	data = bytes.TrimSpace(data)
	envelope := data[bytes.LastIndexByte(data, '\n')+1:]
	var result struct {
		OK bool `json:"ok"`
	}
	if err := json.Unmarshal(envelope, &result); err != nil {
		return 1, fmt.Errorf("area: the beam start inside the area left no envelope in %s: %w; %s", path, err, beamStartOutputWayForward)
	}
	if _, err := out.Write(append(envelope, '\n')); err != nil {
		return 1, err
	}
	if !result.OK {
		return 1, nil
	}
	return 0, nil
}
