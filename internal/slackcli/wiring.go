// wiring.go fills a slackCLI's seams with their production values over a real hub.
// The seams cover the hub's geometry, the creel mailbox, and the beam and pause readers.
// They also cover the relay's dependencies and the hidden read of the token on a terminal.

package slackcli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// relayReexecLockWait is how long a relay that re-executed onto a replaced binary waits for the lock its old image released.
const relayReexecLockWait = 10 * time.Second

// rootProjectHandle is the handle of the board's root project, which no board project takes.
const rootProjectHandle = "P0"

// maxHubFileBytes bounds the relay's read of one file under a hub that runs in a closed area.
const maxHubFileBytes = 64 << 20

// productionCLI returns the slackCLI whose seams PersistentPreRunE fills over a real hub.
func productionCLI() *slackCLI {
	return &slackCLI{
		slackBaseURL:      slackengine.DefaultBaseURL,
		clock:             slackengine.SystemClock{},
		resolveLocation:   lymcwd.Resolve,
		wire:              wireProduction,
		readHiddenLine:    readHiddenTerminalLine,
		showToggle:        reedengine.ShowToggleOutcome,
		requestBarRefresh: reedengine.RequestBarRefresh,
		insideArea:        processInsideArea,
		areaStatus: func() (slackengine.AreaStatus, error) {
			status, _, err := slackengine.StatusFromArea()
			return status, err
		},
		areaPresence: slackengine.SetPresenceThroughArea,
	}
}

// processInsideArea reports whether this process runs inside a closed area.
func processInsideArea() (bool, error) {
	_, inside, err := areaengine.HostProc().Self()
	if err != nil {
		return false, fmt.Errorf("slack: tell whether this process runs inside an area: %w", err)
	}
	return inside, nil
}

// readHiddenTerminalLine prints prompt to standard error and reads one line with echo off when in is a terminal.
// Any other input is left unread and reported as no terminal.
// An interrupt or termination signal during the read restores the terminal's echo and ends the read with an error,
// so the operator's shell is never left with echo off.
func readHiddenTerminalLine(in io.Reader, prompt string) (string, bool, error) {
	file, ok := in.(*os.File)
	if !ok || !term.IsTerminal(int(file.Fd())) {
		return "", false, nil
	}
	fd := int(file.Fd())
	state, err := term.GetState(fd)
	if err != nil {
		return "", true, err
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)
	type readResult struct {
		line []byte
		err  error
	}
	// Buffered, so the read's goroutine never blocks once an interrupt has ended the wait for it.
	read := make(chan readResult, 1)
	fmt.Fprint(os.Stderr, prompt)
	go func() {
		line, err := term.ReadPassword(fd)
		read <- readResult{line, err}
	}()
	// Echo off swallows the operator's Enter, so the newline is printed here to end the prompt's line.
	defer fmt.Fprintln(os.Stderr)
	select {
	case result := <-read:
		return string(result.line), true, result.err
	case <-signals:
		_ = term.Restore(fd, state)
		return "", true, errors.New("interrupted")
	}
}

// wireProduction fills the seams the verb about to run reads.
// A nil location is a worktree-free verb's, which needs only the machine's paths and the relay's three seams:
// each relay seam is told the hub and the prime by its caller.
func wireProduction(c *slackCLI, location *lymcwd.Location) error {
	c.machine = hubgeom.SlackMachine
	if location == nil {
		c.spawnIntermediate = spawnIntermediate
		c.awaitReparent = func(intermediate int) error { return awaitReparent(c.clock, intermediate) }
		c.runRelay = runRelay
		return nil
	}
	primeName, err := fabricengine.PrimeName(location)
	if err != nil {
		return err
	}
	geom, err := hubgeom.SlackGeometry(location.HubPath)
	if err != nil {
		return err
	}
	prime, err := lymcwd.NamedWorktree(location.HubPath, primeName)
	if err != nil {
		return err
	}
	c.geom = geom
	c.worktreeOrch = func() (string, error) { return worktreeOrch(location, primeName, prime, geom.Shortname) }
	c.pane = func() paneCaller { return hubPaneCaller(location.HubPath) }
	c.newSlack = func(baseURL, token string) slackChecks { return slackengine.NewAPI(baseURL, token, &http.Client{}) }
	c.newDialer = func(baseURL, appToken string) slackengine.Dialer {
		return slackengine.NewDialer(baseURL, appToken, &http.Client{}, slackengine.HelloTimeout)
	}
	c.liveHubs = liveHubGeometries
	c.orchAutonomous = func() bool {
		return stopclass.Decide(stopclass.ActionSlackOperatorOnly, hubgeom.Autonomy(location, location.WorktreeName), true) == stopclass.VerdictLym
	}
	c.strandName = func() string { return os.Getenv(agentname.StrandNameEnv) }
	c.newStrandClient = func(strand string) (strandClient, error) {
		client, err := creelcli.NewStrandClient(location, strand)
		if err != nil {
			return nil, err
		}
		return client, nil
	}
	c.ensure = func(geom slackengine.Geometry) (slackengine.StartOutcome, error) {
		return slackengine.EnsureRelay(geom, primeName, func() error { return creelcli.StartHubDaemon(location) })
	}
	c.stop = slackengine.StopRelay
	c.awaitFirstRead = slackengine.AwaitFirstRead
	c.paused = func() (bool, error) { return orchPaused(prime, false, true) }
	return nil
}

// liveHubGeometries lists the Slack geometry of each hub the records of hubs list as live.
// Each geometry uses the shortname its entry holds.
// The records already settled each shortname, so no hub's Bolt record is read.
// A failed read of the records keeps its own message in the chain, and a hub whose geometry fails is named by its path.
func liveHubGeometries() ([]slackengine.Geometry, error) {
	dir, err := standalonestate.UserStateDir()
	if err != nil {
		return nil, fmt.Errorf("slack: find the directory of the records of hubs: %w", err)
	}
	records, err := hubregistry.Open(dir)
	if err != nil {
		return nil, fmt.Errorf("slack: %w", err)
	}
	entries, err := records.Live()
	if err != nil {
		return nil, fmt.Errorf("slack: read the records of hubs in %s: %w", hubregistry.HubDir(dir), err)
	}
	geometries := make([]slackengine.Geometry, 0, len(entries))
	judge := areaengine.HostProc().NewAreaJudge()
	for _, entry := range entries {
		geom, err := hubgeom.SlackGeometryOf(judge, entry.HubPath, entry.Shortname)
		if err != nil {
			return nil, fmt.Errorf("slack: build the Slack geometry of the hub at %s: %w", entry.HubPath, err)
		}
		geometries = append(geometries, geom)
	}
	return geometries, nil
}

// hubPaneCaller describes this process for the pane check, against the strands of the hub at hubPath.
func hubPaneCaller(hubPath string) paneCaller {
	strands, err := creelcli.HubStrands(hubPath)
	return paneCaller{
		PID:        os.Getpid(),
		Strands:    strands,
		StrandsErr: err,
		ParentPID:  proc.ParentPID,
		GOOS:       runtime.GOOS,
		StrandName: os.Getenv(agentname.StrandNameEnv),
	}
}

// worktreeOrch returns the creel name of the orch that runs in the worktree at location and has a slack button.
// That is the hub's own orch in the prime, named primeName, and a beam's orch in a beam's worktree, named by its slug.
// Any other worktree, a pair's or a task's, gives the empty string.
func worktreeOrch(location *lymcwd.Location, primeName string, prime *lymcwd.Location, shortname string) (string, error) {
	if location.WorktreeName == primeName {
		return agentname.Format(shortname, "", agentname.RoleOrch)
	}
	beams, err := beamSlugs(prime, false)
	if err != nil {
		return "", err
	}
	if !slices.Contains(beams, location.WorktreeName) {
		return "", nil
	}
	return agentname.Format(shortname, location.WorktreeName, agentname.RoleOrch)
}

// orchProject names the board project the orch of the beam slug runs: its handle and its slug.
// They are read from the board of the hub at hubPath.
// An empty slug is the hub's own orch, which runs the root project.
// A beam the board holds no project entry for gives an empty handle and the slug itself.
// With areaHub set the board is read with no symbolic link followed under the hub.
func orchProject(hubPath, slug string, areaHub bool) (string, string, error) {
	if slug == "" {
		return rootProjectHandle, boardengine.RootSubject, nil
	}
	tasks, err := boardTasks(hubPath, areaHub)
	if err != nil {
		return "", "", fmt.Errorf("slack: read the board for the project of the beam %s: %w", slug, err)
	}
	for _, task := range tasks {
		if task.Slug == slug && task.Kind == boardengine.KindProject {
			return task.Handle, task.Slug, nil
		}
	}
	return "", slug, nil
}

// boardTasks reads the entries of the board of the hub at hubPath; an absent board holds none.
func boardTasks(hubPath string, areaHub bool) ([]boardengine.Task, error) {
	if !areaHub {
		return boardengine.ReadTasks(fabriclayout.BoardDir(hubPath))
	}
	data, err := readBeneath(hubPath)(filepath.Join(fabriclayout.BoardDir(hubPath), boardengine.BoardFileRel()))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return boardengine.ParseBoardTasks(data)
}

// readBeneath returns the reader of a file under the hub at hubPath that follows no symbolic link.
func readBeneath(hubPath string) func(path string) ([]byte, error) {
	return func(path string) ([]byte, error) {
		file, err := areaengine.OpenRegularBeneath(hubPath, path)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		return io.ReadAll(io.LimitReader(file, maxHubFileBytes))
	}
}

// namedWorktree locates the worktree called name in the hub at hubPath.
// With areaHub set its recorded anchor is read with no symbolic link followed under the hub.
func namedWorktree(hubPath, name string, areaHub bool) (*lymcwd.Location, error) {
	if !areaHub {
		return lymcwd.NamedWorktree(hubPath, name)
	}
	return lymcwd.NamedWorktreeThrough(hubPath, name, readBeneath(hubPath))
}

// beamSlugs lists the slugs of the local beams of the hub whose prime is prime.
// With areaHub set it runs no git and follows no symbolic link under the hub.
func beamSlugs(prime *lymcwd.Location, areaHub bool) ([]string, error) {
	if areaHub {
		return beamSlugsBeneath(prime)
	}
	pairs, err := hubgeom.DobbyStart(prime).Beams()
	if err != nil {
		return nil, err
	}
	slugs := make([]string, 0, len(pairs))
	for _, pair := range pairs {
		slugs = append(slugs, pair.Slug)
	}
	return slugs, nil
}

// beamSlugsBeneath lists the beams of the area hub whose prime is prime, sorted:
// each directory of the hub but the prime's whose origin record marks it a beam.
// Git is not asked, since it would read files that agents write.
func beamSlugsBeneath(prime *lymcwd.Location) ([]string, error) {
	hub, err := areaengine.OpenBeneath(prime.HubPath, ".", os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer hub.Close()
	entries, err := hub.ReadDir(-1)
	if err != nil {
		return nil, fmt.Errorf("slack: list the hub %s: %w", prime.HubPath, err)
	}
	read := readBeneath(prime.HubPath)
	slugs := []string{}
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == prime.WorktreeName {
			continue
		}
		pair, err := lymcwd.NamedWorktreeThrough(prime.HubPath, entry.Name(), read)
		if err != nil {
			return nil, err
		}
		data, err := read(fabricengine.OriginRecordPathFor(pair, entry.Name()))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("slack: read the origin record of %s: %w", entry.Name(), err)
		}
		var origin fabriclayout.Origin
		if err := json.Unmarshal(data, &origin); err != nil {
			return nil, fmt.Errorf("slack: decode the origin record of %s: %w", entry.Name(), err)
		}
		if origin.Beam {
			slugs = append(slugs, entry.Name())
		}
	}
	slices.Sort(slugs)
	return slugs, nil
}

// orchPaused reports whether a pause covers the orch of the worktree at location.
// With areaHub set the pause record is read with no symbolic link followed under the hub.
// Then isPrime tells whether location is the prime, which is otherwise read from the worktree.
func orchPaused(location *lymcwd.Location, areaHub, isPrime bool) (bool, error) {
	if !areaHub {
		pause, err := hubgeom.PauseGeometry(location)
		if err != nil {
			return false, err
		}
		coverage, err := pauserecord.ReadCoverage(pause.RecordPath, pause.Slug, time.Now())
		return coverage.Covered, err
	}
	pause := hubgeom.PauseGeometryAs(location, isPrime)
	data, err := readBeneath(location.HubPath)(pause.RecordPath)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("slack: read the pause record %s: %w", pause.RecordPath, err)
	}
	var record pauserecord.Record
	if err := json.Unmarshal(data, &record); err != nil {
		return false, fmt.Errorf("slack: decode the pause record %s: %w", pause.RecordPath, err)
	}
	return record.CoverageOf(pause.Slug, time.Now()).Covered, nil
}

// programMailbox is the relay's creel mailbox, a program client signing as `<shortname>:SLACK`.
// The client is built on the first call and kept, so a creel that cannot be reached fails the call that needs it;
// it is safe for concurrent use.
type programMailbox struct {
	newClient func() (*creelcli.GoClient, error)
	once      sync.Once
	client    *creelcli.GoClient
	err       error
}

// newProgramMailbox returns the mailbox of the SLACK program of the hub whose prime is prime.
func newProgramMailbox(prime *lymcwd.Location) *programMailbox {
	return &programMailbox{newClient: func() (*creelcli.GoClient, error) {
		return creelcli.NewProgramClient(prime, slackengine.SlackProgram)
	}}
}

// resolve returns the program client, building it on the first call.
func (m *programMailbox) resolve() (*creelcli.GoClient, error) {
	m.once.Do(func() { m.client, m.err = m.newClient() })
	return m.client, m.err
}

// Post leaves body as a message for receiver and returns its id.
func (m *programMailbox) Post(receiver, body string) (int64, error) {
	client, err := m.resolve()
	if err != nil {
		return 0, err
	}
	return client.Post(receiver, body)
}

// ReadAll reads every unread message without waiting and hands them to handle.
func (m *programMailbox) ReadAll(handle func([]creelengine.Message) error) error {
	client, err := m.resolve()
	if err != nil {
		return err
	}
	return client.ReadAll(handle)
}

// ReadWait blocks until there is unread mail and hands it to handle, up to timeout.
func (m *programMailbox) ReadWait(timeout time.Duration, handle func([]creelengine.Message) error) error {
	client, err := m.resolve()
	if err != nil {
		return err
	}
	return client.ReadWait(timeout, handle)
}

// TakeMachine answers the pending messages to orchs of other machines, oldest first.
func (m *programMailbox) TakeMachine() ([]creelengine.MachineOutbound, error) {
	client, err := m.resolve()
	if err != nil {
		return nil, err
	}
	return client.TakeMachine()
}

// ReportMachine tells creel the relay holds message id for reason.
func (m *programMailbox) ReportMachine(id int64, reason string) error {
	client, err := m.resolve()
	if err != nil {
		return err
	}
	return client.ReportMachine(id, reason)
}

// SettleMachineDelivered settles message id as posted to Slack at slackTS.
func (m *programMailbox) SettleMachineDelivered(id int64, slackTS string) error {
	client, err := m.resolve()
	if err != nil {
		return err
	}
	return client.SettleMachineDelivered(id, slackTS)
}

// SettleMachineReturned settles message id as returned to its sender for reason.
func (m *programMailbox) SettleMachineReturned(id int64, reason string) error {
	client, err := m.resolve()
	if err != nil {
		return err
	}
	return client.SettleMachineReturned(id, reason)
}

// DeliverMachine offers creel one message from an orch of another machine and answers the id it has here.
func (m *programMailbox) DeliverMachine(mail creelengine.MachineMail) (int64, error) {
	client, err := m.resolve()
	if err != nil {
		return 0, err
	}
	return client.DeliverMachine(mail)
}

// spawnIntermediate is the double fork's intermediate step for the hub at hubPath.
func spawnIntermediate(hubPath, primeName string) error {
	geom, err := hubgeom.SlackGeometry(hubPath)
	if err != nil {
		return err
	}
	return slackengine.SpawnRelayFromIntermediate(geom, primeName)
}

// awaitReparent waits until this process is no longer a child of intermediate.
// A parent that cannot be read reads as no parent, which is not the intermediate.
func awaitReparent(clock slackengine.Clock, intermediate int) error {
	parent := func() int {
		pid, _ := proc.ParentPID(os.Getpid())
		return pid
	}
	return slackengine.AwaitReparent(intermediate, parent, clock, slackengine.ReparentBound)
}

// runRelay runs the relay of the hub at hubPath, whose prime worktree is primeName, until ctx ends.
// It reads the credentials without refusing a missing token: the relay itself tells the operator which one is missing.
// With areaSupervised the relay registers no run-process record, since its area's supervisor ends it.
func runRelay(ctx context.Context, hubPath, primeName string, areaSupervised bool) error {
	geom, err := hubgeom.SlackGeometry(hubPath)
	if err != nil {
		return err
	}
	credentials, err := slackengine.ReadCredentials(geom.TokenPath)
	if err != nil {
		return err
	}
	prime, err := namedWorktree(hubPath, primeName, geom.AreaHub)
	if err != nil {
		return err
	}
	client := &http.Client{}
	deps := slackengine.RelayDeps{
		Mailbox: newProgramMailbox(prime),
		Slack:   slackengine.NewAPI(slackengine.DefaultBaseURL, credentials.BotToken, client),
		Dial:    slackengine.NewDialer(slackengine.DefaultBaseURL, credentials.AppToken, client, slackengine.HelloTimeout),
		Hub: slackengine.Hub{
			Beams: func() ([]string, error) { return beamSlugs(prime, geom.AreaHub) },
			Paused: func(receiver string) (bool, error) {
				return receiverPaused(hubPath, prime, receiver, geom.AreaHub)
			},
			Project: func(slug string) (string, string, error) { return orchProject(hubPath, slug, geom.AreaHub) },

			MachineNames:   machinename.Names,
			MentionWindow:  func() (time.Duration, error) { return mentionWindow(prime, geom.AreaHub) },
			OrchAutonomous: func(orch string) (bool, error) { return orchAutonomous(prime, orch) },
			OpenKnockOffs:  func() ([]slackengine.OpenKnockOff, error) { return openKnockOffs(prime, geom.AreaHub) },
		},
		LiveHubs:       liveHubGeometries,
		Clock:          slackengine.SystemClock{},
		PID:            os.Getpid,
		ReexecLockWait: relayReexecLockWait,
		CheckBinary:    selfexec.New().CheckWith,
		ReapInherited: func() error {
			_, err := proc.ReapInheritedChildren()
			return err
		},
		Register: func() error {
			return runproc.Register(geom.RunProcDir, runproc.HubOwner, runproc.SelfRecord(runproc.RoleSlackRelay))
		},
	}
	if areaSupervised {
		deps.Register = func() error { return nil }
	}
	return slackengine.RunRelay(ctx, geom, deps)
}

// mentionWindow reads `slack.remind_after_min` of the hub whose prime is prime.
// Within that window a repeat of one knock-off mentions the operator no more.
// With areaHub set each config file is opened with no symbolic link followed under the hub.
func mentionWindow(prime *lymcwd.Location, areaHub bool) (time.Duration, error) {
	dirs := fabricengine.ConfigDirs(prime)
	if areaHub {
		open := func(path string) (*os.File, error) { return areaengine.OpenRegularBeneath(prime.HubPath, path) }
		dirs.OpenLayer = &open
	}
	config, err := slackengine.LoadConfig(dirs)
	return time.Duration(config.RemindAfterMin) * time.Minute, err
}

// orchAutonomous reports whether the slack-operator-only row narrows the Slack posts of the orch named orch.
// It reads the prime's autonomy for the hub's own orch, and the beam's own for a beam's orch.
func orchAutonomous(prime *lymcwd.Location, orch string) (bool, error) {
	name, err := agentname.Parse(orch)
	if err != nil {
		return false, err
	}
	worktree := prime.WorktreeName
	if name.Slug != "" {
		worktree = name.Slug
	}
	return stopclass.Decide(stopclass.ActionSlackOperatorOnly, hubgeom.Autonomy(prime, worktree), true) == stopclass.VerdictLym, nil
}

// openKnockOffs lists the knock-offs the dobbies of the hub whose prime is prime hold open, the prime's and each beam's.
// With areaHub set every file it reads under the hub is opened with no symbolic link followed.
func openKnockOffs(prime *lymcwd.Location, areaHub bool) ([]slackengine.OpenKnockOff, error) {
	beams, err := beamSlugs(prime, areaHub)
	if err != nil {
		return nil, err
	}
	worktrees := []*lymcwd.Location{prime}
	for _, slug := range beams {
		worktree, err := namedWorktree(prime.HubPath, slug, areaHub)
		if err != nil {
			return nil, fmt.Errorf("slack: locate the beam %s: %w", slug, err)
		}
		worktrees = append(worktrees, worktree)
	}
	var open []slackengine.OpenKnockOff
	for _, worktree := range worktrees {
		current, err := dobbyState(filepath.Join(hubgeom.DobbyBeamDir(worktree), dobbyengine.StateFileName), prime.HubPath, areaHub)
		if err != nil {
			return nil, err
		}
		open = append(open, dobbyengine.OpenKnockOffs(current)...)
	}
	return open, nil
}

// dobbyState reads the dobby state record at path, and reads an absent record as empty.
// With areaHub set the record is read with no symbolic link followed under the hub at hubPath.
func dobbyState(path, hubPath string, areaHub bool) (dobbyengine.State, error) {
	if !areaHub {
		current, _, err := dobbyengine.ReadState(path)
		return current, err
	}
	data, err := readBeneath(hubPath)(path)
	if errors.Is(err, fs.ErrNotExist) {
		return dobbyengine.State{}, nil
	}
	if err != nil {
		return dobbyengine.State{}, fmt.Errorf("slack: read the dobby state record %s: %w", path, err)
	}
	var current dobbyengine.State
	if err := json.Unmarshal(data, &current); err != nil {
		return dobbyengine.State{}, fmt.Errorf("slack: decode the dobby state record %s: %w", path, err)
	}
	return current, nil
}

// receiverPaused reports whether a pause covers the orch named receiver:
// the prime's for the hub's own orch, and the beam's own for a beam's.
// With areaHub set every file it reads under the hub is opened with no symbolic link followed.
func receiverPaused(hubPath string, prime *lymcwd.Location, receiver string, areaHub bool) (bool, error) {
	name, err := agentname.Parse(receiver)
	if err != nil {
		return false, err
	}
	worktree := prime
	if name.Slug != "" {
		if worktree, err = namedWorktree(hubPath, name.Slug, areaHub); err != nil {
			return false, fmt.Errorf("locate the orch of %s: %w", receiver, err)
		}
	}
	return orchPaused(worktree, areaHub, name.Slug == "")
}
