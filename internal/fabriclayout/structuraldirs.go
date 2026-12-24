// structuraldirs.go holds the two structural directory sets, which never come from config.

package fabriclayout

import "github.com/Knatte18/loomyard/internal/lymdirs"

// StructuralCommittedDirs returns the durable, git-tracked structural directory set: `_lym` alone.
// Its membership is structural, never config or env-overridable (the Cwd Resolution Invariant):
// every lym module fails without `_lym`, so an operator-editable `fabric.pathspec` must not decide it.
// Each call returns a fresh slice.
func StructuralCommittedDirs() []string {
	return []string{lymdirs.LymDirName}
}

// StructuralNeverCommittedDirs returns the machine-local, never-git-tracked structural directory set: `.lym` alone.
// Its membership is structural, never config or env-overridable (the Cwd Resolution Invariant):
// every lym module fails without the scratch directory `.lym`,
// so an operator-editable `fabric.pathspec` must not decide it.
// Each call returns a fresh slice.
func StructuralNeverCommittedDirs() []string {
	return []string{lymdirs.DotLymDirName}
}
