package landingshed

import "context"

// NewTestDeps hands the package's one Deps builder to the external test package.
var NewTestDeps = newTestDeps

// ParentMergeTip hands the external test package the parent tip choice of a merge.
// The merge waits for no queue front and takes no owed local tip.
func ParentMergeTip(ctx context.Context, deps Deps, producer string) (string, string, error) {
	return parentMergeTip(ctx, deps, newParentGuard(deps), producer, false, false)
}
