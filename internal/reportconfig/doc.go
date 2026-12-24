// doc.go carries the package godoc for reportconfig.

// Package reportconfig owns the hub-wide report.yaml: the thresholds of `lym report` figures that a hub tunes.
//
// report.cost_min_runs is the run count a cell of `lym report cost` needs before it shows its figures.
// A cell with fewer runs reads "too few runs" instead.
// report.event_retention_days is the number of days the hub's event record keeps a line.
// Both keys are classified cross-pair, so a worktree's local override cannot set either.
//
// A hub that holds no report.yaml gets the template's values.
// Do not merge this package into the report engine: the imports would form a cycle.
// The caller hands LoadConfig the directories (see PATTERN-cwd-resolution).
package reportconfig
