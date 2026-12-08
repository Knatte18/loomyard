// guard.go refuses lym over an area hub from outside its area, wherever the hub comes from.

package areacli

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/lymtemp"
)

// rootCommandName is the name cobra opens every command path with.
const rootCommandName = "lym"

// configCommandName is the command path, below the root, of `lym config`, which takes the module as its argument.
const configCommandName = "config"

// logDirName is the directory in an area state directory that takes the logs of a verb run over the hub from outside.
const logDirName = "logs"

// exemptInvocation is an invocation lym runs over an area hub from outside its area.
type exemptInvocation struct {
	// path is the command path below the root, which covers every command below it unless firstArg is set.
	path string
	// firstArg, when set, is the first argument the command at path alone must carry.
	firstArg string
}

// exemptInvocations are the area group's verbs, the reed attach, help, the area switch's config and the beam start.
// The area switch is exempt so that the area can be turned on or off while the hub is stopped.
// ConfigAreaFromHost then sets it.
// The beam start is exempt so that it starts the area and runs inside it, as BeamStartFromHost does.
var exemptInvocations = []exemptInvocation{
	{path: groupName},
	{path: "reed attach"},
	{path: "help"},
	{path: configCommandName, firstArg: areaengine.ConfigModule},
	{path: "beam start"},
}

// The ways past the refusals.
const (
	hubServerWayForward = "way forward: from a host shell, run `lym s`, `lym beam start` or `lym reed attach`, which run inside the area; " +
		"run any other verb in a pane that `lym reed attach` opens, after `lym area start` when the area is stopped"
	goneFileWayForward = "way forward: run `lym area stop` in the hub from a host shell"
	areaRootWayForward = "way forward: run it from a directory outside every area root"
)

// IsExemptCommand reports whether the command at commandPath, as cobra spells it, may run over an area hub from outside.
// args are its positional arguments.
// These are the area group's verbs, the reed attach, help, `lym config` of the area module and the beam start.
func IsExemptCommand(commandPath string, args []string) bool {
	for _, exempt := range exemptInvocations {
		full := rootCommandName + " " + exempt.path
		if exempt.firstArg != "" {
			if commandPath == full && len(args) > 0 && args[0] == exempt.firstArg {
				return true
			}
			continue
		}
		if commandPath == full || strings.HasPrefix(commandPath, full+" ") {
			return true
		}
	}
	return false
}

// RootCheck refuses an invocation in canonicalCwd, a directory with its links resolved.
// exempt reports whether the invoked command may run over an area hub from outside its area.
// Outside every area it refuses a directory on or under an area root, whatever the command.
// It also refuses, unless the command is exempt, a directory on or under an area hub the process is outside.
// Each refusal names the way forward.
// Off Linux, where no area runs, it refuses nothing.
func RootCheck(canonicalCwd string, exempt bool) error {
	if runtime.GOOS != "linux" {
		return nil
	}
	insideKey, inside, err := selfArea()
	if err != nil {
		return err
	}
	if !inside {
		if root, found := areaRootHolding(canonicalCwd); found {
			return fmt.Errorf("area: %s lies under the area root %s, which agents write; %s", canonicalCwd, root, areaRootWayForward)
		}
	}
	if exempt {
		return nil
	}
	return refuseOverAreaHub(canonicalCwd, insideKey)
}

// LogDirUnderAreaHub reports whether canonicalPath lies on or under an area hub whose area this process is outside.
// canonicalPath has its links resolved.
// For such a path, logDir is the directory outside the hub that takes the process's log files.
func LogDirUnderAreaHub(canonicalPath string) (logDir string, under bool, err error) {
	if runtime.GOOS != "linux" {
		return "", false, nil
	}
	insideKey, _, err := selfArea()
	if err != nil {
		return "", false, err
	}
	hubPath, found, err := findAreaHub(canonicalPath, insideKey)
	if err != nil || !found {
		return "", false, err
	}
	p, err := placesOf(hubPath)
	if err != nil {
		return "", false, err
	}
	return filepath.Join(p.stateDir, logDirName), true, nil
}

// GuardPath refuses a path on or under an area hub whose area this process is outside, naming the way forward.
// It resolves the links of the part of path that exists.
// Under a hub it reads only the area switch of a hub with an area file, following no link.
// Off Linux, where no area runs, it refuses nothing.
func GuardPath(path string) error {
	if runtime.GOOS != "linux" {
		return nil
	}
	canonical, err := canonicalExisting(path)
	if err != nil {
		return err
	}
	insideKey, _, err := selfArea()
	if err != nil {
		return err
	}
	return refuseOverAreaHub(canonical, insideKey)
}

// HubRefusal is the refusal of lym outside the area of the area hub at hubPath.
// Its way forward is the hub's own server,
// or a stop for a hub whose area file is gone or whose area.enabled is off while a process of its area runs.
func HubRefusal(hubPath string) error {
	configDir, err := lymConfigDir()
	if err != nil {
		return err
	}
	on, err := areaengine.AreaOn(configDir, hubPath)
	if err != nil {
		return err
	}
	if !on {
		return fmt.Errorf("area: a process of the area of %s still runs though its area file is gone or %s is off, so lym refuses over the hub from outside; %s",
			hubPath, configengine.KeyName(areaengine.ConfigModule, areaengine.EnabledKey), goneFileWayForward)
	}
	return fmt.Errorf("area: %s is an area hub, over which lym refuses from outside its area; %s", hubPath, hubServerWayForward)
}

// refuseOverAreaHub answers the refusal of the nearest area hub at or above canonicalPath not keyed insideKey.
// It answers nil where there is none.
func refuseOverAreaHub(canonicalPath, insideKey string) error {
	hubPath, found, err := findAreaHub(canonicalPath, insideKey)
	if err != nil || !found {
		return err
	}
	return HubRefusal(hubPath)
}

// selfArea answers the hub key of the area this process runs inside, empty and false outside every area.
func selfArea() (string, bool, error) {
	hubKey, inside, err := areaengine.HostProc().Self()
	if err != nil {
		return "", false, fmt.Errorf("area: tell whether this process runs inside an area: %w", err)
	}
	if !inside {
		return "", false, nil
	}
	return hubKey, true, nil
}

// areaRootHolding answers this user's area root under the system temp directory that is or holds canonicalPath.
func areaRootHolding(canonicalPath string) (string, bool) {
	temp := os.TempDir()
	if resolved, err := filepath.EvalSymlinks(temp); err == nil {
		temp = resolved
	}
	relative, err := filepath.Rel(temp, canonicalPath)
	if err != nil {
		return "", false
	}
	first, _, _ := strings.Cut(relative, string(filepath.Separator))
	// An area root's name ends in a hash of its hub path, after the last dash.
	sample := filepath.Base(lymtemp.AreaRootPath(temp, os.Getuid(), ""))
	if !strings.HasPrefix(first, sample[:strings.LastIndex(sample, "-")+1]) {
		return "", false
	}
	return filepath.Join(temp, first), true
}

// canonicalExisting answers path made absolute, with the links of its deepest resolvable ancestor resolved.
func canonicalExisting(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("area: make the path %s absolute: %w", path, err)
	}
	existing, rest := absolute, ""
	for {
		resolved, err := filepath.EvalSymlinks(existing)
		if err == nil {
			return filepath.Join(resolved, rest), nil
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			return absolute, nil
		}
		rest = filepath.Join(filepath.Base(existing), rest)
		existing = parent
	}
}
