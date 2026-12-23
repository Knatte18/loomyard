// fixerattempts_test.go — tier0 unit tests for the fixer attempt record.

package landingshed

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestFixerAttempts(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("RoundTripsUnderItsOwnEntry", func(t *testing.T) {
		t.Parallel()
		path := FixerAttemptsPath(filepath.Join(t.TempDir(), "scratch"), "merge-in")
		want := FixerAttempts{Entry: 3, Spent: 2, Baseline: "abc123", Halt: "review-capped", Reviewed: "r1", ReviewRounds: 2, FixReview: "review.md", Findings: []string{"f1 loosens an assertion"}, AcceptedHead: "h9"}

		if err := WriteFixerAttempts(path, want); err != nil {
			t.Fatalf("WriteFixerAttempts() = %v; want nil", err)
		}
		got, err := ReadFixerAttempts(path, 3)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("ReadFixerAttempts(entry 3) = %+v, %v; want %+v, nil", got, err, want)
		}
	})

	t.Run("OtherEntryAndAbsentFileReadZero", func(t *testing.T) {
		t.Parallel()
		path := FixerAttemptsPath(t.TempDir(), "finalize")
		if got, err := ReadFixerAttempts(path, 5); err != nil || !reflect.DeepEqual(got, FixerAttempts{Entry: 5}) {
			t.Errorf("ReadFixerAttempts(absent) = %+v, %v; want a zero record for entry 5, nil", got, err)
		}

		if err := WriteFixerAttempts(path, FixerAttempts{Entry: 3, Spent: 2}); err != nil {
			t.Fatalf("WriteFixerAttempts() = %v; want nil", err)
		}
		if got, err := ReadFixerAttempts(path, 4); err != nil || !reflect.DeepEqual(got, FixerAttempts{Entry: 4}) {
			t.Errorf("ReadFixerAttempts(other entry) = %+v, %v; want a zero record for entry 4, nil", got, err)
		}
	})

	t.Run("ToleratesAnUnknownKey", func(t *testing.T) {
		t.Parallel()
		path := FixerAttemptsPath(t.TempDir(), "merge-in")
		if err := os.WriteFile(path, []byte(`{"entry":1,"spent":2,"future_key":"x"}`), 0o644); err != nil {
			t.Fatalf("WriteFile() = %v; want nil", err)
		}
		if got, err := ReadFixerAttempts(path, 1); err != nil || got.Spent != 2 {
			t.Errorf("ReadFixerAttempts(unknown key) = %+v, %v; want Spent 2, nil", got, err)
		}
	})

	t.Run("RefusesAnUndecodableFileNamingIt", func(t *testing.T) {
		t.Parallel()
		path := FixerAttemptsPath(t.TempDir(), "merge-in")
		if err := os.WriteFile(path, []byte("not json"), 0o644); err != nil {
			t.Fatalf("WriteFile() = %v; want nil", err)
		}
		if _, err := ReadFixerAttempts(path, 1); err == nil || !strings.Contains(err.Error(), path) {
			t.Errorf("ReadFixerAttempts(undecodable) error = %v; want one naming %s", err, path)
		}
	})

}
