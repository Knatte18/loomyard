package landingshed

import "context"

// NewTestDeps is a test Deps builder.
var NewTestDeps = newTestDeps

// ParentMergeTip returns the parent tip choice of a merge.
// The merge waits for no queue front and takes no owed local tip.
func ParentMergeTip(ctx context.Context, deps Deps, producer string) (string, string, error) {
	return parentMergeTip(ctx, deps, newParentGuard(deps), producer, false, false)
}
