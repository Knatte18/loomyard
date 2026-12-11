// autonomytable.go implements `lym beam autonomy`.
// It prints a worktree's autonomy level beside the settlement table's action rows.

package beamcli

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// autonomyView is the result of `beam autonomy`: the worktree it read, the level it reads, and the table.
type autonomyView struct {
	// Worktree names the worktree whose level was read.
	Worktree string `json:"worktree"`
	// Level is the worktree's level, or off when the level did not read.
	Level string `json:"level"`
	// Read reports whether the level read; when it did not, every row is taken as at off.
	Read bool `json:"read"`
	// Table is the settlement table's action rows as one markdown table, every config key named in full.
	Table string `json:"table"`
}

// autonomyCmd returns the `beam autonomy` verb.
func autonomyCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "autonomy",
		Short:       "print this worktree's autonomy level and the table of what each level lets the orch decide",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Prints the worktree's ` + autonomyName() + ` level, read as a run reads it, and the
settlement table's action rows: one row per kind of decision, one column per
level. A cell names who takes the action: the operator, the orch, lym, held
(nobody, the run is held) or none, or the setting that decides. A cell reading
"orch, reports" has the orch take the action and report it to the operator
afterwards. A level that did not read prints off with read false.
It writes nothing.

It runs from the prime or a beam.

Example:
  lym beam autonomy`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runVerb(cmd, func(_ context.Context, acting string, prime *lymcwd.Location) (any, error) {
				return readAutonomy(prime, acting)
			})
		},
	}
}

// readAutonomy reads the level of the worktree named acting in the hub of prime and pairs it with the table.
// A level that did not read reads as off; a value the key does not take is also returned as the refusal naming its fix.
func readAutonomy(prime *lymcwd.Location, acting string) (*autonomyView, error) {
	level, refusal, read := hubgeom.AutonomyWithRefusal(prime, acting)
	return &autonomyView{Worktree: acting, Level: string(level), Read: read, Table: autonomyTable()}, refusal
}

// autonomyTable returns the settlement table's action rows as one markdown table, every config key named in full.
func autonomyTable() string {
	return stopclass.RenderActions(autonomyTableKeys())
}

// autonomyTableKeys maps each setting key an action row names to its display name.
func autonomyTableKeys() map[stopclass.SettingKey]string {
	beamKey := func(key string) string { return configengine.KeyName(beamsetting.Module, key) }
	return map[stopclass.SettingKey]string{
		stopclass.KeyAutonomy:              autonomyName(),
		stopclass.KeyTriageCadence:         beamKey(beamsetting.TriageCadenceKey),
		stopclass.KeyTriageTypes:           beamKey(beamsetting.TriageTypesKey),
		stopclass.KeyTriageBatchMin:        beamKey(beamsetting.TriageBatchMinKey),
		stopclass.KeyTriageBatchCount:      beamKey(beamsetting.TriageBatchCountKey),
		stopclass.KeyDiscussionInteractive: loomengine.FullKeyName(loomengine.DiscussionInteractiveKey),
		stopclass.KeyRaddleAutoApprove:     loomengine.FullKeyName(loomengine.RaddleAutoApproveKey),
		stopclass.KeyDriftJudgeAskParent:   configengine.KeyName(driftengine.ConfigModule, driftengine.KeyJudgeAskParent),
		stopclass.KeyOrchWakeBatched:       beamKey(beamsetting.OrchWakeBatchedKey),
		stopclass.KeyReportBatchMin:        beamKey(beamsetting.ReportBatchMinKey),
		stopclass.KeyMaxRuns:               maxRunsName(),
		stopclass.KeyGateHost:              beamKey(beamsetting.GateHostKey),
	}
}
