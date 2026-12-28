// watchshare.go renders the farm's share of a WSL machine's threads for the farm window, and reads its keys.
// It also measures the share in Linux, where the farm user's processes run.

package farmserve

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
)

const (
	// effectiveCPUsFile lists the CPUs the processes of a cgroup may run on.
	effectiveCPUsFile = "cpuset.cpus.effective"
	// cpuUseFile holds the CPU time a cgroup has used.
	cpuUseFile = "cpu.stat"
	// cpuUseKey opens the line of cpuUseFile that holds that time in microseconds.
	cpuUseKey = "usage_usec "
	// leastUseSpan is the shortest time the use of threads is measured over.
	leastUseSpan = 500 * time.Millisecond
	// longestCount is the most digits a typed count has.
	longestCount = 4
	// onePressGap is the longest time between two bytes a terminal sends for one press of a key.
	// It is shorter than a person takes from one key to the next.
	onePressGap = 50 * time.Millisecond
)

const (
	keyBackspace = 0x7f
	keyCtrlH     = 0x08
	keyEscape    = 0x1b
)

// The bytes that end a terminal's escape sequence lie in this range.
const (
	firstSequenceEnd = 0x40
	lastSequenceEnd  = 0x7e
)

// escapeState says how far into a terminal's escape sequence the keys pressed are.
type escapeState int

const (
	noEscape escapeState = iota
	afterEscape
	inSequence
)

// shareKeys are the farm window's single keys, each with the eighths of the machine's threads it stands for.
var shareKeys = []struct {
	key     byte
	eighths int
}{{'a', 8}, {'t', 6}, {'f', 5}, {'h', 4}, {'l', 2}}

// ShareKeys turns the keys pressed in the farm window into thread counts.
// The zero ShareKeys has nothing typed.
type ShareKeys struct {
	// Note is what the window says of the last count taken, empty for nothing.
	Note string

	typed  string
	escape escapeState
	// lastByte is when the last byte of the escape sequence arrived.
	lastByte time.Time
}

// Press takes one key that arrived at now on a machine of threads threads.
// It returns the count the key chose and whether it chose one.
// A single key chooses its part of the threads, and digits choose a count once Enter follows them.
// The bytes a terminal sends for a key such as Delete or an arrow, or for Alt with a key, choose and type nothing.
// Every key clears Note.
func (k *ShareKeys) Press(key byte, now time.Time, threads int) (int, bool) {
	k.Note = ""
	if k.takeSequenceByte(key, now) {
		return 0, false
	}
	for _, offered := range shareKeys {
		if key == offered.key {
			k.typed = ""
			return max(threads*offered.eighths/8, 1), threads > 0
		}
	}
	switch {
	case key >= '0' && key <= '9' && len(k.typed) < longestCount:
		k.typed += string(key)
	case key == keyBackspace || key == keyCtrlH:
		k.typed = k.typed[:max(len(k.typed)-1, 0)]
	case key == '\n' || key == '\r':
		count, err := strconv.Atoi(k.typed)
		k.typed = ""
		return count, err == nil && count > 0 && threads > 0
	}
	return 0, false
}

// takeSequenceByte reports whether key, which arrived at now, is part of an escape sequence, and follows the sequence.
// A key that arrives in one press with an escape is part of it, and one pressed later is not.
// An escape also drops what is typed.
func (k *ShareKeys) takeSequenceByte(key byte, now time.Time) bool {
	if now.Sub(k.lastByte) > onePressGap {
		k.escape = noEscape
	}
	switch {
	case key == keyEscape:
		k.typed, k.escape = "", afterEscape
	case k.escape == noEscape:
		return false
	case k.escape == afterEscape && (key == '[' || key == 'O'):
		k.escape = inSequence
	case k.escape == afterEscape || (key >= firstSequenceEnd && key <= lastSequenceEnd):
		k.escape = noEscape
	}
	k.lastByte = now
	return true
}

// SliceReading is what Linux says of the farm user's processes.
type SliceReading struct {
	// CPUs is how many CPUs they may use, and Online how many Linux has; both are 0 when Fault is set.
	CPUs, Online int
	// Fault is why the CPUs are not known.
	Fault error
	// Used is how many threads' worth of CPU time they use now, below 0 while that is not known.
	Used float64
}

// SliceMeter reads the cgroup of the farm user's processes.
// It is not safe for concurrent use.
type SliceMeter struct {
	root, slice string
	used        float64
	usage       int64
	at          time.Time
}

// NewSliceMeter returns the meter of this machine's farm user.
func NewSliceMeter() (*SliceMeter, error) {
	farmUser, err := user.Lookup(netdirs.FarmUserName)
	if err != nil {
		return nil, fmt.Errorf("look up the farm user: %w", err)
	}
	return &SliceMeter{root: cgroupRoot, slice: filepath.Join("user.slice", "user-"+farmUser.Uid+".slice"), used: -1}, nil
}

// Read returns what Linux says at now.
// The use is that since the call before, so the first call does not know it.
func (m *SliceMeter) Read(now time.Time) SliceReading {
	reading := SliceReading{}
	// A user with no process has no cgroup, and the one above would name CPUs that are not the user's.
	if _, err := os.Stat(filepath.Join(m.root, m.slice)); errors.Is(err, fs.ErrNotExist) {
		reading.Fault = errors.New("the farm user runs no process now")
	} else {
		reading.CPUs, reading.Fault = m.effectiveCPUs(m.slice)
	}
	if reading.Fault == nil {
		reading.Online, reading.Fault = m.effectiveCPUs(".")
	}
	if reading.Fault != nil {
		reading.CPUs, reading.Online = 0, 0
	}
	if span := now.Sub(m.at); span >= leastUseSpan {
		usage, known := m.readUsage()
		m.used = -1
		if known && !m.at.IsZero() && usage >= m.usage {
			m.used = float64(usage-m.usage) / float64(span.Microseconds())
		}
		m.usage, m.at = usage, now
		if !known {
			m.at = time.Time{}
		}
	}
	reading.Used = m.used
	return reading
}

// effectiveCPUs returns how many CPUs the processes of the cgroup at slice, a path under the root, may use.
// A cgroup with no such file of its own has the CPUs of the nearest one above that has it.
func (m *SliceMeter) effectiveCPUs(slice string) (int, error) {
	for {
		path := filepath.Join(m.root, slice, effectiveCPUsFile)
		listed, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) && slice != "." {
			slice = filepath.Dir(slice)
			continue
		}
		if err != nil {
			return 0, err
		}
		cpus, err := peerengine.ParseCPUs(strings.TrimSpace(string(listed)))
		if err != nil {
			return 0, fmt.Errorf("read %s: %w", path, err)
		}
		return len(cpus), nil
	}
}

// readUsage returns the CPU time in microseconds the farm user's processes have used, and whether it was read.
func (m *SliceMeter) readUsage() (int64, bool) {
	data, err := os.ReadFile(filepath.Join(m.root, m.slice, cpuUseFile))
	if err != nil {
		return 0, false
	}
	for line := range bytes.Lines(data) {
		if text, found := strings.CutPrefix(string(line), cpuUseKey); found {
			usage, err := strconv.ParseInt(strings.TrimSpace(text), 10, 64)
			return usage, err == nil
		}
	}
	return 0, false
}

// ShareLines renders the farm's share of the machine's threads as the lines of a terminal view:
// the remembered count, what gaming mode does to it, the share as read back, and the farm's use of it.
// status says how many run slots are in use, which stand there only while the farm serves.
// With keys the last lines offer the counts and show what is typed; nil offers none.
func ShareLines(view peerengine.ShareView, slice SliceReading, status PeerStatus, keys *ShareKeys) []string {
	lines := []string{rememberedLine(view), gamingLine(view)}
	lines = append(lines, heldLines(view, slice)...)
	lines = append(lines, useLine(view, slice, status))
	if keys != nil {
		lines = append(lines, "")
		lines = append(lines, keyLines(view, keys)...)
	}
	return lines
}

// rememberedLine says which count the farm remembers.
func rememberedLine(view peerengine.ShareView) string {
	switch {
	case view.Threads == 0:
		return "The farm's count: every thread of the machine."
	case len(view.Machine) == 0:
		return fmt.Sprintf("The farm's count: %d threads.", view.Threads)
	}
	return fmt.Sprintf("The farm's count: %s, of the machine's %d.", threadsText(view.Remembered), len(view.Machine))
}

// gamingLine says what gaming mode does to the farm's CPUs, and why.
// Its slot limit holds whatever the line says.
func gamingLine(view peerengine.ShareView) string {
	program := printable(view.Program)
	switch {
	case view.Program == "":
		return "Gaming mode is off: no listed program runs."
	case view.Overridden:
		return "Gaming mode's CPUs wait: the count was chosen while " + program + " runs, and stands until it ends."
	case slices.Equal(view.InForce, view.Remembered):
		return "Gaming mode is on, since " + program + " runs, and leaves the count as it is."
	case len(view.InForce) == len(view.Remembered):
		return "Gaming mode has moved the farm to " + threadsText(view.InForce) + ", since " + program + " runs."
	}
	return "Gaming mode has lowered it to " + threadsText(view.InForce) + ", since " + program + " runs."
}

// heldLines say which CPUs the farm has now on Windows and in Linux, and how that differs from what it is to have.
func heldLines(view peerengine.ShareView, slice SliceReading) []string {
	var lines []string
	differs := false
	if view.HeldFault != "" {
		lines = append(lines, "Now on Windows: cannot be read: "+printable(view.HeldFault)+".")
	} else {
		left := "no CPU is left to everything else alone"
		others := slices.DeleteFunc(slices.Clone(view.Machine), func(cpu int) bool { return slices.Contains(view.Held, cpu) })
		if len(others) > 0 {
			left = "CPUs " + peerengine.FormatCPUs(others) + " are left to everything else"
		}
		lines = append(lines, "Now on Windows: "+threadsText(view.Held)+"; "+left+".")
		differs = !slices.Equal(view.Held, view.InForce)
	}
	if slice.Fault != nil {
		lines = append(lines, "Now in Linux: cannot be read: "+slice.Fault.Error()+".")
	} else {
		lines = append(lines, fmt.Sprintf("Now in Linux: %d threads.", slice.CPUs))
		differs = differs || (len(view.InForce) > 0 && slice.CPUs != min(len(view.InForce), slice.Online))
	}
	if differs {
		lines = append(lines, "THIS DIFFERS from what the farm is to have, "+threadsText(view.InForce)+
			`. When it stays so, %ProgramData%\`+peerengine.HostScriptLog+" on Windows may name the cause.")
	}
	return lines
}

// useLine says how many of its threads the farm uses now, and how many run slots.
func useLine(view peerengine.ShareView, slice SliceReading, status PeerStatus) string {
	line := "In use: the threads in use are not known yet"
	if slice.Used >= 0 {
		line = fmt.Sprintf("In use: about %d threads", int(math.Round(slice.Used)))
		if slice.CPUs > 0 {
			line = fmt.Sprintf("In use: about %d of %d threads", int(math.Round(slice.Used)), slice.CPUs)
		}
	}
	if status.Serving {
		held := 0
		for _, run := range status.Runs {
			held += len(run.Slots)
		}
		line += fmt.Sprintf(", and %d of %d run slots", held, view.Pool)
	}
	return line + "."
}

// keyLines offer the keys with their counts, mark the remembered one, and show what is typed and the last note.
func keyLines(view peerengine.ShareView, keys *ShareKeys) []string {
	if len(view.Machine) == 0 {
		return []string{"The keys work once the farm's script on Windows has named the machine's CPUs."}
	}
	lines := []string{"Press a key to change the farm's count, which is marked *:"}
	for _, offered := range shareKeys {
		cpus := view.CPUsOf(max(len(view.Machine)*offered.eighths/8, 1))
		mark := " "
		if slices.Equal(cpus, view.Remembered) {
			mark = "*"
		}
		lines = append(lines, fmt.Sprintf("%s %c  %s", mark, offered.key, threadsText(cpus)))
	}
	lines = append(lines, "  or type another count and press Enter: "+keys.typed)
	if keys.Note != "" {
		lines = append(lines, keys.Note)
	}
	return lines
}

// threadsText names cpus, which are sorted, by their count and their numbers on Windows.
func threadsText(cpus []int) string {
	return fmt.Sprintf("%d threads, CPUs %s", len(cpus), peerengine.FormatCPUs(cpus))
}
