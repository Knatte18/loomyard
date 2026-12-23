// statusline.go composes the status line command every launch sets, and keeps the launch's cached status line.
// The command names the account, kind, model and launch it records under.
// It prints the cached line without starting lym while that line stands.

package claudeengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// operatorKind is the kind of session the status line of the operator's own session records.
const operatorKind = "operator"

// unnamedKind is the kind of session a launch with no role records.
const unnamedKind = "session"

// unnamedModelKey is the model key a launch that names no model records: the provider's default model.
const unnamedModelKey = "default"

// statusLineRefreshSeconds is the status line's refreshInterval, in seconds: the sample spacing,
// so a session whose event-driven status line runs go quiet still samples its account.
// It also paces the session beat,
// so it must stay shorter than the age at which a reader takes the beat as stale.
const statusLineRefreshSeconds = int(sampleSpacing / time.Second)

// statusLineCacheSpan is how long a launch's cached status line stands before its status line runs lym again.
// It is shorter than the refresh interval,
// so a quiet session's timed run always finds the line due and samples its account.
const statusLineCacheSpan = sampleSpacing / 2

// statusLineLaunch is what a launch's status line tells of the launch besides its account.
type statusLineLaunch struct {
	// kind is the kind of session.
	kind string
	// model is the model key the launch resolved.
	model string
	// id is the launch's own id.
	id string
	// activity is the path of the activity stamp the launch's hooks touch; empty for a launch whose hooks touch none.
	activity string
	// beat is the path of the session beat every status line run touches; empty for a launch that keeps none.
	beat string
}

// statusLineCommand returns the command Claude Code runs as a session's status line on account, a number or `default`.
// It runs the lym binary at lymPath as `claude statusline` for the account with the launch's kind, model and id,
// and its activity stamp when it has one, each value single-quoted.
// It first touches the launch's session beat when it has one, and a failed touch changes nothing else.
// It then reads the launch's cached status line in the machine-wide Claude account directory machineDir.
// While that line stands it prints the line instead of running lym.
func statusLineCommand(lymPath, account, machineDir string, launch statusLineLaunch) string {
	command := shQuote(lymPath) + " claude statusline " + shQuote(account) +
		" --kind " + shQuote(launch.kind) + " --model " + shQuote(launch.model) + " --launch " + shQuote(launch.id)
	if launch.activity != "" {
		command += " --activity " + shQuote(launch.activity)
	}
	command = cachedStatusLineCommand(statusLineCachePath(machineDir, launch.id), command)
	if launch.beat != "" {
		command = "touch " + shQuote(launch.beat) + " 2>/dev/null; " + command
	}
	return command
}

// cachedStatusLineCommand returns a POSIX shell command that prints the cached status line at cachePath while it stands.
// Otherwise the shell command runs command in its place.
// The cache file holds the Unix second its line falls due, then the line.
// While the line stands, the command reads the payload on standard input to its end and prints the line.
// Doing so it starts no process but `date`.
// A missing, unreadable or due cache runs command with the payload still unread on standard input.
func cachedStatusLineCommand(cachePath, command string) string {
	return `if { read -r due && read -r line; } 2>/dev/null <` + shQuote(cachePath) +
		` && [ "$(date +%s)" -lt "$due" ] 2>/dev/null` +
		`; then while read -r payload; do :; done; printf '%s\n' "$line"; else exec ` + command + `; fi`
}

// statusLineCachePath returns the path of the cached status line of launch.
// dir is the machine-wide Claude account directory.
func statusLineCachePath(dir, launch string) string {
	return filepath.Join(dir, lymdirs.ClaudeStatusLineDirName, launch)
}

// writeStatusLineCache writes line as the cached status line of launch in dir, standing until due.
// A reader never sees a partial write.
func writeStatusLineCache(dir, launch, line string, due time.Time) error {
	path := statusLineCachePath(dir, launch)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create the status line cache directory: %w", err)
	}
	return fsx.AtomicWriteBytes(path, fmt.Appendf(nil, "%d\n%s\n", due.Unix(), line))
}

// removeStatusLineCache removes the cached status line of launch in dir, which a launch without one lacks.
// A removal that fails is logged and leaves the file.
func removeStatusLineCache(dir, launch string) {
	if err := os.Remove(statusLineCachePath(dir, launch)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		logger.Warn("claudeengine: a pruned launch's cached status line was not removed", "launch", launch, "error", err)
	}
}

// sweepStatusLineCaches removes each file of dir's status line cache directory older than ledgerPruneAge at now,
// so a file no launch's pruning reaches, such as an interrupted write's temporary file, does not stay.
// A listing or removal that fails is logged.
func sweepStatusLineCaches(dir string, now time.Time) {
	cacheDir := filepath.Join(dir, lymdirs.ClaudeStatusLineDirName)
	entries, err := os.ReadDir(cacheDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		logger.Warn("claudeengine: the cached status lines were not listed", "error", err)
	}
	for _, entry := range entries {
		info, err := entry.Info()
		// A file another call removed or replaced since the listing has nothing left to sweep.
		if err != nil || now.Sub(info.ModTime()) <= ledgerPruneAge {
			continue
		}
		if err := os.Remove(filepath.Join(cacheDir, entry.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
			logger.Warn("claudeengine: an old cached status line was not removed", "file", entry.Name(), "error", err)
		}
	}
}

// sessionKind returns the kind of session a launch records.
// It reads the launch's row name rowName, its role and its agents.yaml role configRole.
// A run's producer, perch or fixer records its row name; any other launch records its role, which is `orch` for an orch.
// A launch with neither takes its config role, and with none of the three it is unnamedKind.
func sessionKind(rowName, role string, configRole agentconfig.Role) string {
	switch {
	case rowName != "":
		return rowName
	case role != "":
		return role
	case configRole != "":
		return string(configRole)
	}
	return unnamedKind
}

// modelKey returns the model key a launch on model records, unnamedModelKey for a launch that names none.
func modelKey(model string) string {
	if model == "" {
		return unnamedModelKey
	}
	return model
}

// operatorModel returns the model key the operator's own session runs on: the value of the last `--model` in args.
// Args with none run on the provider's default model, unnamedModelKey.
func operatorModel(args []string) string {
	model := ""
	for i, arg := range args {
		if value, found := strings.CutPrefix(arg, "--model="); found {
			model = value
		} else if arg == "--model" && i+1 < len(args) {
			model = args[i+1]
		}
	}
	return modelKey(model)
}

// operatorStatusLineArgs returns the arguments that give the operator's session on account number lym's status line.
// The session is an `operator` session on the model args name, under a newly minted launch id.
// Its status line caches its line in the machine-wide Claude account directory machineDir.
// When the running lym binary does not resolve the session runs without the status line, and the gap is logged.
// When args carry a `--settings` of their own, the gap that may leave is logged too.
func operatorStatusLineArgs(number int, args []string, machineDir string) ([]string, error) {
	if slices.ContainsFunc(args, func(arg string) bool { return arg == "--settings" || strings.HasPrefix(arg, "--settings=") }) {
		logger.Warn("claudeengine: the operator's own --settings may replace lym's status line in the operator's session", "account", number)
	}
	lymPath, err := LymBinary()
	if err != nil {
		logger.Warn("claudeengine: the operator's session runs without lym's status line, since the running lym binary does not resolve", "account", number, "error", err)
		return nil, nil
	}
	launchID, err := newSessionID()
	if err != nil {
		return nil, fmt.Errorf("claudeengine: mint the launch id of the operator's session: %w", err)
	}
	command := statusLineCommand(lymPath, strconv.Itoa(number), machineDir, statusLineLaunch{kind: operatorKind, model: operatorModel(args), id: launchID})
	settings, err := addStatusLine([]byte("{}"), command)
	if err != nil {
		return nil, fmt.Errorf("claudeengine: build the status line settings of the operator's session: %w", err)
	}
	return []string{"--settings", string(settings)}, nil
}
