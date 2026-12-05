// Package notebooklint keeps the outputs of a Jupyter notebook out of a change.
// A notebook a change edits is committed lean: no code cell holds an output or an execution count.
// Outputs checked into git are clutter, and figures can run a repository's history to gigabytes.
//
// LintCommitRange finds each `.ipynb` file that the commits from a base to HEAD add or change.
// It reads each one at HEAD with the repository's filters applied, for a gate that verifies the committed tree.
// It reports each one that still holds outputs, is no notebook's JSON, or is older than nbformat 4.
// StripChanged clears the outputs and execution counts of each notebook the working tree changes against a base.
// It covers committed and uncommitted changes and untracked files, and rewrites only a notebook that held any.
// Both read only the notebooks the change touches.
// A notebook the change leaves alone is never judged or rewritten, whatever outputs it holds.
// Both are told the worktree and the base and resolve no cwd.
//
// A stripped notebook is rewritten as nbformat writes one: keys sorted, one space of indent and a closing newline.
// Every key besides a code cell's outputs and execution count keeps its value, and numbers keep their text.
// Bound: a notebook that git holds in another layout is reformatted whole the first time it is stripped.
package notebooklint
