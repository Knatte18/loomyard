// entries_format.go puts the told format step behind the rows whose agents write code.
// Each wraps the row's finished producer, so the step runs after the row's last gate and after every fixer of the row.

package shedrecipe

import (
	"slices"

	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// formatWhenDone returns a code-writing row's producer with the format step run once it reports Done.
// An env with no format step or no merge base reader gets producer back.
func formatWhenDone(producer shedengine.ShedProducer, row RowIdentity, env Env) shedengine.ShedProducer {
	if env.FormatStep == nil || env.VerifyMergeBase == nil {
		return producer
	}
	return loomshed.WithFormatStepOnDone(producer, row.Name, env.VerifyMergeBase, env.FormatStep, env.NotifyParent)
}

// formatWhenFixed returns a code-fixing row's producer with the format step run once it hands on a finished fix.
// An env with no format step or no merge base reader gets producer back.
func formatWhenFixed(producer shedengine.ShedProducer, row RowIdentity, env Env) shedengine.ShedProducer {
	if env.FormatStep == nil || env.VerifyMergeBase == nil {
		return producer
	}
	return loomshed.WithFormatStepOnFix(producer, row.Name, env.VerifyMergeBase, env.FormatStep, env.NotifyParent)
}

// verifiesCode reports whether spec holds the "verify" gate.
// On an engine many rows share, that gate marks a row as one that writes code.
func verifiesCode(spec shuttleengine.GateSpec) bool {
	return slices.ContainsFunc(spec, func(entry shuttleengine.GateEntry) bool { return entry.Name == gateVerify })
}
