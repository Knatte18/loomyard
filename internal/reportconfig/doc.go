// doc.go carries the package godoc for reportconfig.

// Package reportconfig owns the hub-wide report.yaml: the thresholds of `lym report` figures that a hub tunes.
//
// report.cost_min_runs is the run count a cell of `lym report cost` needs before it shows its figures.
// A cell with fewer runs reads "too few runs" instead.
// The raddle agent prices every pair's proposals from those figures.
// report.event_retention_days is the number of days the hub's event record keeps a line.
// Both keys are classified cross-pair, so a worktree's local override cannot set either.
//
// LoadConfig degrades to the template when the hub holds no report.yaml.
// The module sits apart from the report engine because configreg registers its template,
// and the engine already reaches configreg through its own imports.
// LoadConfig never resolves cwd itself: the caller hands it the directories (see PATTERN-cwd-resolution).
package reportconfig
