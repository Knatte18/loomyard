//go:build !linux

// ownuser_other.go refuses own-user mode where Linux namespaces are missing.

package farmserve

import "context"

// EnterOwnUser refuses, since own-user mode needs Linux.
func EnterOwnUser(context.Context, string, []string, IDFiles) (int, error) { return 0, errNoNamespaces }

// AwaitOwnUserIDs refuses, since own-user mode needs Linux.
func AwaitOwnUserIDs() (<-chan struct{}, error) { return nil, errNoNamespaces }

// MountOwnUser refuses, since own-user mode needs Linux.
func MountOwnUser(string, string) error { return errNoNamespaces }
