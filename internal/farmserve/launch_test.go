// launch_test.go covers how a runner's start falls back from a user namespace of its own to the server's.

package farmserve_test

import (
	"errors"
	"fmt"
	"reflect"
	"syscall"
	"testing"

	"github.com/Knatte18/loomyard/internal/farmserve"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestStartInNamespaces(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	nestedErr := fmt.Errorf("fork/exec runner: %w", syscall.EPERM)
	serverErr := fmt.Errorf("fork/exec runner: %w", syscall.EACCES)
	tests := []struct {
		name string
		// nested and server are what the start in each user namespace returns.
		nested, server error
		// wantCalls are the nested values start is called with, in order.
		wantCalls []bool
		// wantErr is the returned error's text; empty for no error.
		wantErr string
		// wantWrapped are the errors the returned error wraps.
		wantWrapped []error
	}{
		{"ANestedStartThatStartsIsTheOnlyStart", nil, serverErr, []bool{true}, "", nil},
		{
			"ANestedStartThatFailsForAnotherCauseIsNotRetried",
			fmt.Errorf("fork/exec runner: %w", syscall.ENOENT), serverErr, []bool{true},
			"fork/exec runner: no such file or directory", []error{syscall.ENOENT},
		},
		{"ARefusedNestedStartFallsBackToTheServers", nestedErr, nil, []bool{true, false}, "", nil},
		{
			"AFailedFallbackNamesBothErrors",
			nestedErr, serverErr, []bool{true, false},
			"in a user namespace of its own: fork/exec runner: operation not permitted; " +
				"in the server's user namespace: fork/exec runner: permission denied",
			[]error{nestedErr, serverErr},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var calls []bool

			err := farmserve.StartInNamespaces(func(nested bool) error {
				calls = append(calls, nested)
				if nested {
					return tt.nested
				}
				return tt.server
			})

			if !reflect.DeepEqual(calls, tt.wantCalls) {
				t.Errorf("start calls = %v; want %v", calls, tt.wantCalls)
			}
			if got := fmt.Sprint(err); (err == nil) != (tt.wantErr == "") || (err != nil && got != tt.wantErr) {
				t.Errorf("StartInNamespaces() error = %v; want %q", err, tt.wantErr)
			}
			for _, wrapped := range tt.wantWrapped {
				if !errors.Is(err, wrapped) {
					t.Errorf("StartInNamespaces() error = %v; want it to wrap %v", err, wrapped)
				}
			}
		})
	}
}
