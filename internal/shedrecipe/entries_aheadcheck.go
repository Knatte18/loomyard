// entries_aheadcheck.go implements aheadCheckEntry, the Constructor for the "AheadCheck" registry row,
// and the seat table of the row's check session, built from the settings the row names.

package shedrecipe

import (
	"fmt"
	"math"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// The Config keys of the AheadCheck row, each naming the module.key setting it reads at call time.
const (
	// aheadModelSettingKey names the check session's model-spec setting.
	aheadModelSettingKey = "model_setting"
	// aheadFallbackModelSettingKey names the setting whose value, or its first entry, serves when the model setting is empty.
	aheadFallbackModelSettingKey = "fallback_model_setting"
	// aheadWaitSettingKey names the setting holding the snapshot wait in minutes.
	aheadWaitSettingKey = "snapshot_wait_setting"
)

// aheadCheckStencil is the stencil that opens the check session.
const aheadCheckStencil = "loom-template-ahead-check"

// aheadCheckRole is the strand role of the check session.
const aheadCheckRole = "ahead-check"

// aheadCheckTimeout bounds the check session's run: it reads documents and writes one short file.
const aheadCheckTimeout = 30 * time.Minute

// aheadVerdictAttempts is the verdict gate's re-prompt budget.
const aheadVerdictAttempts = 3

// aheadCheckEntry is the Constructor for the "AheadCheck" registry row.
// Its three Config keys each name a module.key setting, read at every call:
// the check session's model-spec, the setting that serves when it is empty, and the snapshot wait in minutes.
// The record, its lock, the snapshots directory, the verdict file and Env.DecisionRecordPath must be absolute;
// the Dependencies, Snapshot and SetAheadOf seams of Env.AheadCheck and Env.Seats must be non-nil.
// It returns loomshed.NewAheadCheck over a MultiLLM producer whose one seat opens the loom-template-ahead-check stencil.
func aheadCheckEntry(row RowIdentity, cfg Config, env Env) (shedengine.ShedProducer, error) {
	const entry = "AheadCheck"
	if err := configRejectUnknown(cfg, aheadModelSettingKey, aheadFallbackModelSettingKey, aheadWaitSettingKey); err != nil {
		return nil, err
	}
	for _, key := range []string{aheadModelSettingKey, aheadFallbackModelSettingKey, aheadWaitSettingKey} {
		_, named, err := settingRef(entry, row, cfg, key, env)
		if err != nil {
			return nil, err
		}
		if !named {
			return nil, fmt.Errorf("shedrecipe: %s: row %q: config key %q names no setting; way forward: set %s to a module.key setting reference in the recipe", entry, row.Name, key, key)
		}
	}
	deps := env.AheadCheck
	for _, path := range []struct{ field, value string }{
		{"AheadCheck.RecordPath", deps.RecordPath},
		{"AheadCheck.RecordLockPath", deps.RecordLockPath},
		{"AheadCheck.SnapshotsDir", deps.SnapshotsDir},
		{"AheadCheck.VerdictPath", deps.VerdictPath},
		{"DecisionRecordPath", env.DecisionRecordPath},
	} {
		if err := requireAbsRoot(entry, path.field, path.value); err != nil {
			return nil, err
		}
	}
	for _, seam := range []struct {
		field string
		value any
	}{
		{"AheadCheck.Dependencies", deps.Dependencies},
		{"AheadCheck.Snapshot", deps.Snapshot},
		{"AheadCheck.SetAheadOf", deps.SetAheadOf},
		{"Seats", env.Seats},
	} {
		if err := requireSeam(entry, seam.field, seam.value); err != nil {
			return nil, err
		}
	}

	deps.Now = env.Now
	deps.SnapshotWait = func() (time.Duration, error) { return aheadSnapshotWait(entry, row, cfg, env) }
	tables := func() (seatengine.Table, error) {
		spec, ref, err := aheadCheckModel(entry, row, cfg, env)
		if err != nil {
			return seatengine.Table{}, err
		}
		parsed, err := modelspec.Parse(spec)
		if err != nil {
			return seatengine.Table{}, fmt.Errorf("shedrecipe: %s: row %q: setting %s: %w", entry, row.Name, configengine.KeyName(ref.Module, ref.Key), err)
		}
		resolved, err := env.Models.Resolve(parsed)
		if err != nil {
			return seatengine.Table{}, fmt.Errorf("shedrecipe: %s: row %q: setting %s: %w", entry, row.Name, configengine.KeyName(ref.Module, ref.Key), err)
		}
		return AheadCheckTable(env.DecisionRecordPath, deps.SnapshotsDir, deps.VerdictPath,
			shuttleengine.NewModelChoice(resolved), shuttleengine.ModelKey{Module: ref.Module, Key: ref.Key}), nil
	}
	session := shedadapters.NewMultiLLMProducerSourced(row.Name, tables, env.Seats, env.Now, nil).KeepGateFindings(env.gateFindingsPath(row.Name))
	return loomshed.NewAheadCheck(row.Name, session, deps), nil
}

// AheadCheckTable builds the seat table of the plan-ahead check session.
// Its one seat is a non-interactive lead whose only output is the verdict file.
// Its gate holds the handoff until the verdict parses against the snapshots under snapshotsDir.
func AheadCheckTable(recordPath, snapshotsDir, verdictPath string, model shuttleengine.ModelChoice, modelKey shuttleengine.ModelKey) seatengine.Table {
	sampleDir := loomengine.AheadSnapshotDir(snapshotsDir, "<slug>")
	return seatengine.Table{
		RolePrefix: aheadCheckRole,
		Segment:    segmentcolor.Plan,
		Timeout:    aheadCheckTimeout,
		Gate: shuttleengine.GateSpec{{
			Name:     "verdict",
			Gate:     loomshed.NewAheadVerdictGate(verdictPath, snapshotsDir),
			Attempts: aheadVerdictAttempts,
		}},
		Values: map[string]string{
			"record_path":     recordPath,
			"snapshots_dir":   snapshotsDir,
			"snapshot_record": loomengine.AheadSnapshotRecord(sampleDir),
			"snapshot_plan":   loomengine.AheadSnapshotPlanDir(sampleDir),
			"verdict_path":    verdictPath,
			"verdict_ahead":   loomshed.AheadVerdictAhead,
			"verdict_wait":    loomshed.AheadVerdictWait,
		},
		Seats: []seatengine.Seat{{
			Stencil:     aheadCheckStencil,
			ConfigRole:  agentconfig.RoleAheadCheck,
			ModelChoice: model,
			ModelKey:    modelKey,
			Inputs:      []string{recordPath, snapshotsDir},
			Outputs:     []string{verdictPath},
		}},
	}
}

// aheadCheckModel returns the check session's model-spec and the setting it came from.
// It is the model setting's value when that is a non-empty string.
// Otherwise it is the fallback setting's value, or that value's first entry when it is a list.
// A fallback with no model-spec, and a value of any other shape, is refused naming the setting in full.
func aheadCheckModel(entry string, row RowIdentity, cfg Config, env Env) (string, settingReference, error) {
	value, ref, _, err := readSetting(entry, row, cfg, aheadModelSettingKey, env)
	if err != nil {
		return "", settingReference{}, err
	}
	switch spec := value.(type) {
	case nil:
	case string:
		if spec != "" {
			return spec, ref, nil
		}
	default:
		return "", settingReference{}, fmt.Errorf("shedrecipe: %s: row %q: setting %s holds a %T, want a model-spec; way forward: set it to a model-spec, or \"\" to take %s",
			entry, row.Name, configengine.KeyName(ref.Module, ref.Key), value, aheadFallbackName(entry, row, cfg, env))
	}

	fallback, fallbackRef, _, err := readSetting(entry, row, cfg, aheadFallbackModelSettingKey, env)
	if err != nil {
		return "", settingReference{}, err
	}
	var first any = fallback
	if list, ok := fallback.([]any); ok && len(list) > 0 {
		first = list[0]
	}
	if spec, ok := first.(string); ok && spec != "" {
		return spec, fallbackRef, nil
	}
	return "", settingReference{}, fmt.Errorf("shedrecipe: %s: row %q: setting %s is empty and %s holds no model-spec to take; way forward: set either to a model-spec",
		entry, row.Name, configengine.KeyName(ref.Module, ref.Key), configengine.KeyName(fallbackRef.Module, fallbackRef.Key))
}

// aheadFallbackName returns the full name of the fallback model setting, or the Config key when it cannot be read.
func aheadFallbackName(entry string, row RowIdentity, cfg Config, env Env) string {
	ref, named, err := settingRef(entry, row, cfg, aheadFallbackModelSettingKey, env)
	if err != nil || !named {
		return aheadFallbackModelSettingKey
	}
	return configengine.KeyName(ref.Module, ref.Key)
}

// aheadSnapshotWait returns the snapshot wait the wait setting holds in minutes.
// A value that is not a whole number, or one below 1, is refused naming the setting in full and the command that sets it.
func aheadSnapshotWait(entry string, row RowIdentity, cfg Config, env Env) (time.Duration, error) {
	value, ref, _, err := readSetting(entry, row, cfg, aheadWaitSettingKey, env)
	if err != nil {
		return 0, err
	}
	name := configengine.KeyName(ref.Module, ref.Key)
	minutes, whole := 0, false
	switch v := value.(type) {
	case int:
		minutes, whole = v, true
	case int64:
		minutes, whole = int(v), true
	case float64:
		minutes, whole = int(v), v == math.Trunc(v)
	}
	if !whole {
		return 0, fmt.Errorf("shedrecipe: %s: row %q: setting %s holds %v, want a whole number of minutes; way forward: run \"lym config %s --set %s=<minutes>\" with 1 or more",
			entry, row.Name, name, value, ref.Module, ref.Key)
	}
	if minutes < 1 {
		return 0, fmt.Errorf("shedrecipe: %s: row %q: setting %s holds %d, below 1; way forward: run \"lym config %s --set %s=<minutes>\" with 1 or more",
			entry, row.Name, name, minutes, ref.Module, ref.Key)
	}
	return time.Duration(minutes) * time.Minute, nil
}
