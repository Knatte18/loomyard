// boltstage.go holds the rule of which paths a board write stages and which it records as written.

package fabriccore

// BoltWrittenPath is what is read of one path a board write returned.
// InHead is read only for a path not on disk, and only when HEAD exists; otherwise it is false.
type BoltWrittenPath struct {
	Path   string
	OnDisk bool
	InHead bool
}

// BoltWrittenVerdict is what a board write's paths mean for its commit and its record.
// Stage holds the paths git can stage: those on disk, and those HEAD holds, whose deletion is then staged.
// A path in neither place is left out, since git refuses to add a path that matches nothing.
// Written holds the paths on disk, the only ones a write left behind.
type BoltWrittenVerdict struct {
	Stage   []string
	Written []string
}

// JudgeBoltWrittenPaths decides the stageable and the written paths of a board write, each in the order given.
func JudgeBoltWrittenPaths(paths []BoltWrittenPath) BoltWrittenVerdict {
	var verdict BoltWrittenVerdict
	for _, path := range paths {
		if path.OnDisk {
			verdict.Written = append(verdict.Written, path.Path)
		}
		if path.OnDisk || path.InHead {
			verdict.Stage = append(verdict.Stage, path.Path)
		}
	}
	return verdict
}
