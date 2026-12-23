// rate.go holds the measurements of finished blocks and the context rate taken from them.

package rewriteengine

import (
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/state"
)

// DefaultRate is the context tokens a worker is reckoned to spend per byte of its files when no measurement says better.
const DefaultRate = 1.25

// measurementsFileName names the file that holds a worktree's measurements.
const measurementsFileName = "measurements.json"

// Measurement is the context the worker of one finished block used.
type Measurement struct {
	// Planned is when the block's plan was made, which tells apart blocks of one name in two plans.
	Planned time.Time `json:"planned"`
	Block   string    `json:"block"`
	Round   string    `json:"round"`
	Model   string    `json:"model"`
	Effort  string    `json:"effort"`
	// Bytes is the size of the block's files before the rewrite.
	Bytes int `json:"bytes"`
	// Peak is the most context tokens the worker held.
	Peak int `json:"peak"`
}

// measurementRecord is the stored form of a worktree's measurements.
type measurementRecord struct {
	Measurements []Measurement `json:"measurements"`
}

// MeasuredRate returns the context tokens per byte for a round on a model with its effort,
// and the number of measurements it rests on.
// It is the highest rate among the round's measured blocks on that model and effort.
// A block whose peak is mostly the start cost does not count.
// With no block that counts, the rate is the default one and the number is zero.
func MeasuredRate(measurements []Measurement, round string, choice shuttleengine.ModelChoice) (float64, int) {
	highest, blocks := 0.0, 0
	for _, m := range measurements {
		if m.Round != round || m.Model != choice.Model || m.Effort != choice.Effort {
			continue
		}
		if m.Bytes == 0 || m.Peak <= 2*StartTokens {
			continue
		}
		highest = max(highest, float64(m.Peak-StartTokens)/float64(m.Bytes))
		blocks++
	}
	if blocks == 0 {
		return DefaultRate, 0
	}
	return highest, blocks
}

// ReadMeasurements returns the measurements stored in the worktree anchored at anchor.
func ReadMeasurements(anchor string) ([]Measurement, error) {
	file := measurementsPath(anchor)
	record, _, err := state.ReadJSON[measurementRecord](file, file+".lock")
	if err != nil {
		return nil, fmt.Errorf("read the measurements in %s: %w", file, err)
	}
	return record.Measurements, nil
}

// StorePeak stores peak as the measurement of a block of plan in the worktree anchored at anchor.
// The peak is above zero, and it takes the place of the block's earlier measurement.
func StorePeak(anchor string, plan Plan, block Block, peak int) error {
	file := measurementsPath(anchor)
	err := state.UpdateJSON(file, file+".lock", func(record measurementRecord, _ bool) (measurementRecord, error) {
		record.Measurements = slices.DeleteFunc(record.Measurements, func(m Measurement) bool {
			return m.Block == block.Name && m.Planned.Equal(plan.Created)
		})
		record.Measurements = append(record.Measurements, Measurement{
			Planned: plan.Created, Block: block.Name, Round: plan.Round,
			Model: block.Model, Effort: block.Effort, Bytes: block.Bytes, Peak: peak,
		})
		return record, nil
	})
	if err != nil {
		return fmt.Errorf("the block passes, but its peak could not be stored in %s: %w", file, err)
	}
	return nil
}

// measurementsPath returns the file that holds the measurements of the worktree anchored at anchor.
func measurementsPath(anchor string) string {
	return filepath.Join(anchor, lymdirs.DotLymDirName, lymdirs.RewriteDirName, measurementsFileName)
}
