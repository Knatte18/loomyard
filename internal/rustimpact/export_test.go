// export_test.go exposes the parse of cargo's output, which the public surface reaches through a real cargo alone.

package rustimpact

// ParseMetadata returns the workspace that output of `cargo metadata --no-deps` describes.
// Its paths are relative to worktree.
// No member may depend by path on a crate that is no member.
func ParseMetadata(output []byte, worktree string) (Workspace, error) {
	metadata, err := parseMetadata(output)
	if err != nil {
		return Workspace{}, err
	}
	return workspaceOf(metadata, nil, worktree)
}
