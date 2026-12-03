// statusline.go composes the status line command every launch sets.
// The command names the account, kind, model and launch it records under.

package claudeengine

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/logger"
)

// operatorKind is the kind of session the status line of the operator's own session records.
const operatorKind = "operator"

// unnamedKind is the kind of session a launch with no role records.
const unnamedKind = "session"

// unnamedModelKey is the model key a launch that names no model records: the provider's default model.
const unnamedModelKey = "default"

// statusLineRefreshSeconds is the status line's refreshInterval, in seconds: the sample spacing,
// so a session whose event-driven status line runs go quiet still samples its account.
const statusLineRefreshSeconds = int(sampleSpacing / time.Second)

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
}

// statusLineCommand returns the command Claude Code runs as a session's status line on account, a number or `default`.
// It is the lym binary at lymPath running `claude statusline` for the account with the launch's kind, model and id,
// and its activity stamp when it has one, each value single-quoted.
func statusLineCommand(lymPath, account string, launch statusLineLaunch) string {
	command := shQuote(lymPath) + " claude statusline " + shQuote(account) +
		" --kind " + shQuote(launch.kind) + " --model " + shQuote(launch.model) + " --launch " + shQuote(launch.id)
	if launch.activity != "" {
		command += " --activity " + shQuote(launch.activity)
	}
	return command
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
// When the running lym binary does not resolve the session runs without the status line, and the gap is logged.
// When args carry a `--settings` of their own, the gap that may leave is logged too.
func operatorStatusLineArgs(number int, args []string) ([]string, error) {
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
	command := statusLineCommand(lymPath, strconv.Itoa(number), statusLineLaunch{kind: operatorKind, model: operatorModel(args), id: launchID})
	settings, err := addStatusLine([]byte("{}"), command)
	if err != nil {
		return nil, fmt.Errorf("claudeengine: build the status line settings of the operator's session: %w", err)
	}
	return []string{"--settings", string(settings)}, nil
}
