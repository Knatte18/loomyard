// Package retroengine plans a retro:
// the landed runs it covers, the stamp that names it and the board task that audits them.
//
// A retro is one darn task.
// Its writer runs the retro's scripts over the records and transcripts of every run covered.
// It reads a few of the runs closely and writes a report of proposals under the retro report directory.
// The task's slug and the report's directory share one name, the slug prefix and the UTC end of the window covered.
// So the newest such name, among the report directories and the board's entries, is the last retro,
// and a retro still in flight counts as one.
// A retro of named runs leaves out other runs landed in the same time.
// So it has a prefix of its own and never counts as the last retro.
// A landing whose run is unknown is in no retro; the plan counts those of its window.
//
// The caller provides the landed runs, the names to search for the last retro,
// and the stencils directory the task body renders from.
package retroengine
