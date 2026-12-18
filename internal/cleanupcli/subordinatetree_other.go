//go:build !linux

// subordinatetree_other.go offers no remover for a denied temp directory, as only Linux maps subordinate ids.

package cleanupcli

import "context"

// subordinateTreeRemover returns nil, so a temp directory the user is denied removing stays in the report as the denial.
func subordinateTreeRemover(context.Context) func(string) error {
	return nil
}
