// probe.go holds the start probes that refuse a machine set up wrongly for a farm.
// It also holds the readers of the swap table, the mount table, the WSL settings and the kernel's release.
// The handshake's self-check is here too.

package farmserve

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/peerservice"
	"github.com/Knatte18/lymnet/spawn"
)

// restartWSLStep ends the way forward of a probe that a WSL setting failed.
// The shutdown has WSL read its settings anew, and nothing but the logon task starts the farm's distribution again.
const restartWSLStep = "run `wsl --shutdown` and then `schtasks /run /tn \"" + peerengine.FarmLogonTask + "\"` from Windows"

// The files the start probes read on a farm machine.
const (
	// swapTable lists the swap areas in use, one per line below a header line.
	swapTable = "/proc/swaps"
	// mountTable is the mount table of the reading process's mount namespace.
	mountTable = "/proc/mounts"
	// wslConfFile holds the WSL settings of the distribution.
	wslConfFile = "/etc/wsl.conf"
	// fileSystemTable lists the file systems, swaps included, that the machine mounts at boot.
	fileSystemTable = "/etc/fstab"
	// cgroupListing names the cgroup of the reading process.
	cgroupListing = "/proc/self/cgroup"
	// cgroupRoot is where the cgroup v2 hierarchy is mounted.
	cgroupRoot = "/sys/fs/cgroup"
)

// The files of a cgroup that tell its swap limit and the controllers it holds, and the names the swap probe looks for.
const (
	cgroupSwapMaxFile     = "memory.swap.max"
	cgroupControllersFile = "cgroup.controllers"
	memoryController      = "memory"
	noSwapLimit           = "0"
)

// defaultRefuseWithin bounds the wait for a connect to a closed loopback port to be refused.
const defaultRefuseWithin = time.Second

// The WSL setting that turns Windows interop off: its section, key and value.
const (
	interopSection = "interop"
	interopKey     = "enabled"
	interopOff     = "false"
)

// windowsDriveFileSystems are the file system types WSL mounts a Windows drive with.
var windowsDriveFileSystems = map[string]bool{"drvfs": true, "9p": true}

// SelfCheckToken is the fixed token the farm end of the handshake's self-check holds.
// The caller end holds it too in production.
var SelfCheckToken = bytes.Repeat([]byte{0x5a}, 32)

// selfCheckBody is the body of each frame the self-check sends.
var selfCheckBody = []byte("self-check")

// ErrMachineProbe says the machine failed a start probe, so no farm server may run on it.
var ErrMachineProbe = errors.New("farmserve: the machine failed a start probe")

// ErrSelfCheck says the farm server binary failed its own handshake self-check.
var ErrSelfCheck = errors.New("farmserve: the farm server binary failed its handshake self-check")

// Probes is the one set of files and addresses the start probes read.
type Probes struct {
	// Swaps is the swap table, which may list a swap only where a cgroup keeps the server out of it.
	Swaps string
	// Cgroup names the server's cgroup, as /proc/self/cgroup does.
	Cgroup string
	// CgroupRoot is the directory the cgroup v2 hierarchy is mounted at.
	CgroupRoot string
	// Mounts is the mount table, which in a WSL distribution must hold no Windows drive.
	Mounts string
	// WSLConf is the WSL settings file, which in a WSL distribution must turn Windows interop off.
	WSLConf string
	// KernelRelease is the running kernel's release, which names a WSL kernel in a WSL distribution.
	KernelRelease string
	// WSLInterop is a file whose existence marks a WSL distribution, whatever its kernel's release names.
	WSLInterop string
	// ClosedPort is a loopback address nothing listens on, whose connect must be refused within RefuseWithin.
	// Empty probes a port the probe binds and closes itself.
	ClosedPort string
	// RefuseWithin bounds the wait for that refusal.
	RefuseWithin time.Duration
	// EffectiveUID returns the effective user id of the process, which must not be root's.
	EffectiveUID func() int
}

// DefaultProbes returns the probes of a farm machine outside tests.
func DefaultProbes() Probes {
	return Probes{
		Swaps: swapTable, Cgroup: cgroupListing, CgroupRoot: cgroupRoot, Mounts: mountTable, WSLConf: wslConfFile,
		KernelRelease: peerservice.KernelReleaseFile, WSLInterop: peerservice.WSLInteropFile,
		RefuseWithin: defaultRefuseWithin, EffectiveUID: os.Geteuid,
	}
}

// ProbeMachine runs every start probe over opts.Probes, and returns ErrMachineProbe joined with a line per failed probe.
// Each line names the cause and the way forward.
// The process must not run as root.
// A connect to a closed loopback port must be refused in time.
// The swap table must list no swap, unless the cgroup of the process or one above it holds a swap limit of 0.
// With opts.AheadOfUnit a listed swap takes a user's systemd manager that holds the memory controller instead.
// In a WSL distribution, which the kernel's release or the WSLInterop file tells, the WSL settings must turn interop off,
// and the mount table must hold no Windows drive; another machine has neither to probe.
// A process of opts.RunnerBinary, started as opts starts each runner, must make a runner's namespaces.
// It must also take its mount steps, set its core file size and install its seccomp filter.
// In own-user mode that process runs as a subordinate id, masks the operator's home and covers the RAM root,
// and its failure names what that mode needs of the machine.
func ProbeMachine(opts Options) error {
	probes := opts.Probes
	runner := launch{binary: opts.RunnerBinary, standIns: opts.StandIns, steps: opts.Steps}
	if opts.OwnUser != nil {
		runner.as, _ = opts.OwnUser.IDs.identityAt(0)
		runner.steps.View.Root = opts.RAMRoot
	}
	namespaces := probeNamespaces(runner)
	if namespaces != nil && opts.OwnUser != nil {
		namespaces = ownUserNeeds(namespaces)
	}
	inWSL, kernelReleaseErr := probeInWSL(probes.WSLInterop, probes.KernelRelease)
	checks := []error{
		probeNotRoot(probes.EffectiveUID()),
		probeClosedPort(probes.ClosedPort, probes.RefuseWithin),
		kernelReleaseErr,
		probeSwaps(opts, inWSL),
	}
	if inWSL {
		checks = append(checks, probeInterop(probes.WSLConf), probeWindowsDrives(probes.Mounts))
	}
	if failures := errors.Join(append(checks, namespaces)...); failures != nil {
		return fmt.Errorf("%w:\n%w", ErrMachineProbe, failures)
	}
	return nil
}

// probeNotRoot returns an error when euid, the process's effective user id, is root's.
// Root in the farm's distribution reaches the Windows host's files, so the server runs as the farm user alone.
func probeNotRoot(euid int) error {
	if euid != 0 {
		return nil
	}
	return fmt.Errorf("the farm server runs as root; way forward: run `lym peer start` on the farm machine, inside the distribution, "+
		"and run the root step it prints, which creates the farm user %s, "+
		"then pair again from the hub's machine with `lym gate farm pair --ssh ssh://%s@<farm machine>:<port>`",
		netdirs.FarmUserName, netdirs.FarmUserName)
}

// probeClosedPort connects to address, or to a loopback port it closes itself when address is empty.
// It returns an error unless the connect is refused within within.
func probeClosedPort(address string, within time.Duration) error {
	if address == "" {
		closed, err := closedLoopbackAddress()
		if err != nil {
			return err
		}
		address = closed
	}
	conn, err := net.DialTimeout("tcp", address, within)
	if err == nil {
		conn.Close()
		return fmt.Errorf("a connect to the closed loopback port %s was accepted; "+
			"way forward: start the farm again, which probes another port", address)
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return nil
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return fmt.Errorf("a connect to the closed loopback port %s was not refused within %s: %w; "+
			"way forward: set networkingMode=nat under [wsl2] in the Windows user's .wslconfig and "+restartWSLStep+", "+
			"since mirrored networking hangs such a connect", address, within, err)
	}
	return fmt.Errorf("a connect to the closed loopback port %s failed: %w; "+
		"way forward: check that the loopback interface is up", address, err)
}

// closedLoopbackAddress returns a loopback address whose port it bound and closed, so nothing listens on it.
func closedLoopbackAddress() (string, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", fmt.Errorf("bind a loopback port to probe: %w", err)
	}
	address := listener.Addr().String()
	return address, listener.Close()
}

// probeInWSL reports whether the file at interopPath exists or the kernel release file at releasePath names a WSL kernel.
// A farm server starts from a systemd unit in a distribution with interop off, where only the kernel's release tells WSL.
// A distribution on a custom kernel whose release does not name WSL has the interop file while interop is on.
// A release file it cannot read counts as WSL, so the WSL probes still run, and its error is returned.
func probeInWSL(interopPath, releasePath string) (bool, error) {
	if _, err := os.Stat(interopPath); err == nil {
		return true, nil
	}
	release, err := ReadKernelRelease(releasePath)
	if err != nil {
		return true, fmt.Errorf("%w; way forward: make %s readable to the farm server, "+
			"or start it where the kernel's release can be read", err, releasePath)
	}
	return peerservice.WSLKernelRelease(release), nil
}

// probeSwaps returns an error naming each swap the swap table lists.
// It returns none where a cgroup keeps the server's memory out of them.
// A run's files live in memory, and a swap would page them to disk.
// The way forward turns swap off in WSL's settings when inWSL, and in the machine's own boot setup otherwise.
// In own-user mode it first names the systemd unit that sets the limit.
func probeSwaps(opts Options, inWSL bool) error {
	probes := opts.Probes
	swaps, err := ReadSwaps(probes.Swaps)
	if err != nil {
		return err
	}
	if len(swaps) == 0 {
		return nil
	}
	listed := probes.Swaps + " lists the swap " + strings.Join(swaps, ", ")
	swapOff := "run `sudo swapoff -a` and remove what turns each swap on at boot, its line in " + fileSystemTable +
		" or its systemd swap or zram unit"
	if inWSL {
		swapOff = "set swap=0 under [wsl2] in the Windows user's .wslconfig and " + restartWSLStep
	}
	switch {
	case opts.AheadOfUnit:
		controllers := userManagerControllers(probes.CgroupRoot, probes.EffectiveUID())
		if holdsMemoryController(controllers) {
			return nil
		}
		return fmt.Errorf("%s, and %s names no %s controller, so the farm server's unit cannot keep its memory out of it; "+
			"way forward: have the user's systemd manager hold that controller, or %s", listed, controllers, memoryController, swapOff)
	case swapLimited(probes.Cgroup, probes.CgroupRoot):
		return nil
	case opts.OwnUser != nil:
		return fmt.Errorf("%s, and no unit keeps the farm server's memory out of it; way forward: run `lym peer start`, "+
			"which starts the server through its unit where the user's systemd manager holds the %s controller, or %s",
			listed, memoryController, swapOff)
	}
	return fmt.Errorf("%s; way forward: %s", listed, swapOff)
}

// swapLimited reports whether the cgroup that the file at listing names, or one above it, may use no swap.
// The hierarchy is mounted at root.
// A process in no cgroup v2 hierarchy has no such limit.
func swapLimited(listing, root string) bool {
	data, err := os.ReadFile(listing)
	if err != nil {
		return false
	}
	for line := range strings.Lines(string(data)) {
		cgroup, unified := strings.CutPrefix(strings.TrimSpace(line), "0::")
		if !unified {
			continue
		}
		// Rooted before the walk, so a listing of `/../..` from another cgroup namespace ends it too.
		for cgroup = path.Clean("/" + cgroup); cgroup != "/"; cgroup = path.Dir(cgroup) {
			limit, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(cgroup), cgroupSwapMaxFile))
			if err == nil && strings.TrimSpace(string(limit)) == noSwapLimit {
				return true
			}
		}
	}
	return false
}

// userManagerControllers returns the file that lists the controllers the systemd manager of the user uid holds.
// The cgroup hierarchy is mounted at root.
func userManagerControllers(root string, uid int) string {
	user := strconv.Itoa(uid)
	return filepath.Join(root, "user.slice", "user-"+user+".slice", "user@"+user+".service", cgroupControllersFile)
}

// holdsMemoryController reports whether the cgroup controllers file at path lists the memory controller.
func holdsMemoryController(path string) bool {
	controllers, err := os.ReadFile(path)
	return err == nil && slices.Contains(strings.Fields(string(controllers)), memoryController)
}

// probeInterop returns an error unless the WSL settings file at path turns Windows interop off.
// A missing file turns nothing off.
func probeInterop(path string) error {
	settings, err := ReadWSLConf(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if strings.EqualFold(settings[interopSection+"."+interopKey], interopOff) {
		return nil
	}
	return fmt.Errorf("%s lacks [%s] %s=%s, so Windows interop stays on; "+
		"way forward: add %s=%s under [%s] in that file and "+restartWSLStep,
		path, interopSection, interopKey, interopOff, interopKey, interopOff, interopSection)
}

// probeWindowsDrives returns an error naming each Windows drive the mount table at path holds.
func probeWindowsDrives(path string) error {
	mounts, err := ReadMounts(path)
	if err != nil {
		return err
	}
	var drives []string
	for _, mount := range mounts {
		if windowsDriveFileSystems[mount.Type] && isWindowsDrive(mount.Source) {
			drives = append(drives, mount.Source+" at "+mount.Target)
		}
	}
	if len(drives) > 0 {
		return fmt.Errorf("%s mounts the Windows drive %s; "+
			"way forward: set enabled=false under [automount] in %s, remove any line of %s that mounts a drive "+
			"and "+restartWSLStep, path, strings.Join(drives, ", "), wslConfFile, fileSystemTable)
	}
	return nil
}

// isWindowsDrive reports whether source opens with a drive letter and a colon, as a Windows drive's mount source does.
func isWindowsDrive(source string) bool {
	if len(source) < 2 || source[1] != ':' {
		return false
	}
	letter := source[0] | 0x20
	return 'a' <= letter && letter <= 'z'
}

// probeNamespaces starts a process of l's binary in a runner's namespaces, as l starts each runner.
// The process takes the mount steps, sets its core file size and installs the seccomp filter, and then ends.
// It returns an error naming what the process wrote when the process fails.
func probeNamespaces(l launch) error {
	var stderr bytes.Buffer
	const what = "namespace probe"
	var cmd *exec.Cmd
	err := l.startInNamespaces(func(nested bool) error {
		stderr.Reset()
		cmd = spawn.Command(context.Background(), l.binary, l.probeArgs()...)
		l.bind(cmd, nested)
		cmd.Stderr = &stderr
		return spawn.Start(cmd, what)
	})
	if err == nil {
		err = spawn.Wait(cmd, what)
	}
	if err != nil {
		return fmt.Errorf("a runner's namespaces, mount steps or seccomp filter failed: %w: %s",
			err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// ReadSwaps returns the file name of each swap area the swap table at path lists, in its order.
// The table's first line is its header.
func ReadSwaps(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("farmserve: read the swap table: %w", err)
	}
	_, entries, _ := strings.Cut(string(data), "\n")
	var files []string
	for line := range strings.Lines(entries) {
		if fields := strings.Fields(line); len(fields) > 0 {
			files = append(files, unescapeMountField(fields[0]))
		}
	}
	return files, nil
}

// Mount is one line of a mount table.
type Mount struct {
	Source  string
	Target  string
	Type    string
	Options []string
}

// ReadMounts returns the mounts of the mount table at path, in its order.
func ReadMounts(path string) ([]Mount, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("farmserve: read the mount table: %w", err)
	}
	return parseMountTable(string(data)), nil
}

// parseMountTable returns the mounts of the mount table text table, in its order.
func parseMountTable(table string) []Mount {
	var mounts []Mount
	for line := range strings.Lines(table) {
		// The fields are the source, the mount point, the type and the options, then two numbers.
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		mounts = append(mounts, Mount{
			Source: unescapeMountField(fields[0]), Target: unescapeMountField(fields[1]),
			Type: fields[2], Options: strings.Split(fields[3], ","),
		})
	}
	return mounts
}

// unescapeMountField undoes the octal escapes the kernel writes in a field of the mount or swap table.
// It covers a space, tab, newline and backslash.
func unescapeMountField(field string) string {
	var unescaped strings.Builder
	for i := 0; i < len(field); i++ {
		if field[i] == '\\' && i+4 <= len(field) {
			if value, err := strconv.ParseUint(field[i+1:i+4], 8, 8); err == nil {
				unescaped.WriteByte(byte(value))
				i += 3
				continue
			}
		}
		unescaped.WriteByte(field[i])
	}
	return unescaped.String()
}

// ReadKernelRelease returns the kernel release the file at path holds, without the spaces and line end around it.
func ReadKernelRelease(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("farmserve: read the kernel's release: %w", err)
	}
	return strings.TrimSpace(string(data)), nil
}

// ReadWSLConf returns the settings of the WSL settings file at path, each keyed "<section>.<key>" in lower case.
// A value keeps its case, with the spaces and double quotes around it removed.
// A '#' starts a comment that runs to the end of its line.
// It returns an error wrapping fs.ErrNotExist for a missing file.
func ReadWSLConf(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("farmserve: read the WSL settings: %w", err)
	}
	settings := map[string]string{}
	section := ""
	for line := range strings.Lines(string(data)) {
		line, _, _ = strings.Cut(line, "#")
		line = strings.TrimSpace(line)
		if name, found := strings.CutPrefix(line, "["); found {
			section = strings.ToLower(strings.TrimSpace(strings.TrimSuffix(name, "]")))
			continue
		}
		key, value, found := strings.Cut(line, "=")
		if !found {
			continue
		}
		value = strings.Trim(strings.TrimSpace(value), `"`)
		settings[section+"."+strings.ToLower(strings.TrimSpace(key))] = value
	}
	return settings, nil
}

// SelfCheck runs the handshake between a farm end and a caller end over an in-memory connection.
// The farm end holds SelfCheckToken and the caller end holds callerToken, and then each sends one frame.
// It returns ErrSelfCheck, wrapping the cause, when either end fails.
// With callerToken equal to SelfCheckToken, that says the binary's own protocol code is broken.
func SelfCheck(ctx context.Context, callerToken []byte) error {
	farmEnd, callerEnd := net.Pipe()
	// Closing both ends releases any half of the check still blocked on the other.
	defer farmEnd.Close()
	defer callerEnd.Close()
	timing := farmwire.DefaultTiming()
	type handshake struct {
		conn *farmwire.Conn
		err  error
	}
	callerDone := make(chan handshake, 1)
	go func() {
		conn, err := farmwire.Handshake(ctx, callerEnd, farmwire.RoleCaller, callerToken, rand.Reader, timing)
		callerDone <- handshake{conn: conn, err: err}
	}()
	farm, err := farmwire.Handshake(ctx, farmEnd, farmwire.RoleFarm, SelfCheckToken, rand.Reader, timing)
	if err != nil {
		// The failed handshake closed the farm end, which ends the caller's half too.
		<-callerDone
		return fmt.Errorf("%w: the farm end's handshake: %w", ErrSelfCheck, err)
	}
	defer farm.Close()
	caller := <-callerDone
	if caller.err != nil {
		return fmt.Errorf("%w: the caller end's handshake: %w", ErrSelfCheck, caller.err)
	}
	defer caller.conn.Close()
	if err := relayFrame(farm, caller.conn, farmwire.Frame{Type: farmwire.FrameHello, Body: selfCheckBody}); err != nil {
		return fmt.Errorf("%w: a frame from the farm end: %w", ErrSelfCheck, err)
	}
	if err := relayFrame(caller.conn, farm, farmwire.Frame{Type: farmwire.FrameProvision, Body: selfCheckBody}); err != nil {
		return fmt.Errorf("%w: a frame from the caller end: %w", ErrSelfCheck, err)
	}
	return nil
}

// relayFrame sends frame from one end and returns an error unless the other end receives it unchanged.
// A send still blocked when it returns ends once its connection is closed.
func relayFrame(from, to *farmwire.Conn, frame farmwire.Frame) error {
	sent := make(chan error, 1)
	go func() { sent <- from.Send(frame) }()
	got, err := to.Receive()
	if err != nil {
		return err
	}
	if err := <-sent; err != nil {
		return err
	}
	if got.Type != frame.Type || !bytes.Equal(got.Body, frame.Body) {
		return fmt.Errorf("a frame of type %d arrived as type %d with body %q", frame.Type, got.Type, got.Body)
	}
	return nil
}
