// commitpathspecs.go decides which record paths a loom commit stages.
// It works from facts about what exists on disk and in the index.

package loomcore

// RecordPresence is one record path a commit may stage, with whether it has anything to stage.
type RecordPresence struct {
	// Rel is the anchor-relative path the commit's pathspec names.
	Rel string
	// Present reports whether the path exists, or for a directory whether it holds a file at any depth.
	Present bool
}

// StatusPathspecFacts are the facts the pathspec of one status commit is decided from.
type StatusPathspecFacts struct {
	// StatusRel is the run's status file, which every status commit stages.
	StatusRel string
	// Reviews is the reviews directory, present when it holds a file.
	Reviews RecordPresence
	// Durable is the loom durable directory, present when it holds a file.
	Durable RecordPresence
	// DriverRecords are the driver's record directories that already hold a file.
	DriverRecords []string
	// Settle is the settle records file, present when it exists.
	Settle RecordPresence
	// Stop is the driver's stop record, present when it exists.
	Stop RecordPresence
	// Usage is the usage directory, present when it holds a file.
	Usage RecordPresence
	// Kept is the kept directory, present when it holds a file.
	Kept RecordPresence
	// PullRequest is the pull request record, present when it exists.
	PullRequest RecordPresence
}

// StatusCommitPathspec returns the pathspec one status commit stages.
// The status file is always included, followed by each present record in a fixed order:
// reviews, durable, the driver's records, settle, stop, usage, kept and the pull request record.
// A directory is staged whole rather than per file, since the staging step runs `git add -- <pathspec>`:
// an archive sibling and the removal of the files it covers then land together.
// Existence alone is not enough for a directory.
// A recipe creates every review row's run directory when it is built,
// so the reviews root holds only empty directories at first.
// Git accepts an empty directory but the commit step then fails with "pathspec did not match any file(s) known to git".
// A directory with no file is therefore nothing to stage, never an error.
func StatusCommitPathspec(facts StatusPathspecFacts) []string {
	paths := []string{facts.StatusRel}
	paths = appendPresent(paths, facts.Reviews, facts.Durable)
	paths = append(paths, facts.DriverRecords...)
	return appendPresent(paths, facts.Settle, facts.Stop, facts.Usage, facts.Kept, facts.PullRequest)
}

// StatusWithKeptPathspec returns the pathspec of a commit of the run's status file alone.
// The kept directory joins when it holds a file.
// Staging the kept directory beside the status file carries the landing record and the index row in the commit.
func StatusWithKeptPathspec(statusRel string, kept RecordPresence) []string {
	return appendPresent([]string{statusRel}, kept)
}

// StagesImplementerDirectory reports whether an implementer's durable directory joins the plan commit's pathspec.
// It joins when it holds a file, or when git tracks a path under it,
// so the deletions of an archived run record stage with the archive.
// tracked is asked only when the directory holds no file.
// A failed tracked check keeps the path, since dropping it could leave the deletions unstaged.
// An archived record alone does not count: once its deletions are committed nothing under the directory is left.
func StagesImplementerDirectory(holdsFile bool, tracked func() (bool, error)) bool {
	if holdsFile {
		return true
	}
	isTracked, err := tracked()
	return err != nil || isTracked
}

// StagesAmendmentRecord reports whether the plan amendment record joins a commit's pathspec.
// It joins when it exists, or when git tracks it, since a tracked record that is absent is a deletion to stage.
// tracked is asked only when the record does not exist.
// A failed tracked check adds nothing, so git is never handed a pathspec that matches nothing.
func StagesAmendmentRecord(exists bool, tracked func() (bool, error)) bool {
	if exists {
		return true
	}
	isTracked, err := tracked()
	return err == nil && isTracked
}

// appendPresent appends the path of each record that is present, in order.
func appendPresent(paths []string, records ...RecordPresence) []string {
	for _, record := range records {
		if record.Present {
			paths = append(paths, record.Rel)
		}
	}
	return paths
}
