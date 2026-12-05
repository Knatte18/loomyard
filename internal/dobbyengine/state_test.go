// state_test.go pins the state record's tolerance:
// the keys a newer binary wrote survive a rewrite, and a damaged file never wedges the beam.

package dobbyengine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestState_RoundTripKeepsUnknownKeys(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("a foreign top-level key, the retired landings_since_test_map and a foreign run key survive an update", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), "state.json")
		written := `{"pid": 1, "foreign_top": "kept", "landings_since_test_map": 4, "runs": {"a": {"full_pass_owed": true, "foreign_run": 7}}}`
		if err := os.WriteFile(path, []byte(written), 0o644); err != nil {
			t.Fatalf("WriteFile() = %v; want nil", err)
		}
		if got, found, err := ReadState(path); err != nil || !found || got.PID != 1 || !got.Runs["a"].FullPassOwed {
			t.Fatalf("ReadState() = %+v, %v, %v; want pid 1 and run a owing a full pass", got, found, err)
		}

		if err := UpdateState(path, func(s *State) error {
			s.PID = 2
			return nil
		}); err != nil {
			t.Fatalf("UpdateState() = %v; want nil", err)
		}

		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("ReadFile() = %v; want nil", err)
		}
		for _, key := range []string{"foreign_top", "landings_since_test_map", "foreign_run"} {
			if !strings.Contains(string(raw), key) {
				t.Errorf("the rewritten record lost %q:\n%s", key, raw)
			}
		}
		got, found, err := ReadState(path)
		if err != nil || !found || got.PID != 2 || !got.Runs["a"].FullPassOwed {
			t.Errorf("ReadState() = %+v, %v, %v; want pid 2 and run a owing a full pass", got, found, err)
		}
	})

	t.Run("a knock-off memory an earlier build recorded under severe reads as KnockOff and is rewritten under knock_off", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), "state.json")
		written := `{"runs": {"a": {"severe": {"posts": [{"key": "Build/1", "at": "2026-12-01T12:00:00Z"}]},
			"knock_off": {"posts": [{"key": "Old/1", "at": "2026-11-01T12:00:00Z"}]}}}}`
		if err := os.WriteFile(path, []byte(written), 0o644); err != nil {
			t.Fatalf("WriteFile() = %v; want nil", err)
		}
		got, found, err := ReadState(path)
		if err != nil || !found || len(got.Runs["a"].KnockOff.Posts) != 1 || got.Runs["a"].KnockOff.Posts[0].Key != "Build/1" {
			t.Fatalf("ReadState() = %+v, %v, %v; want run a's KnockOff holding the post of Build/1", got, found, err)
		}

		if err := UpdateState(path, func(s *State) error {
			s.PID = 4
			return nil
		}); err != nil {
			t.Fatalf("UpdateState() = %v; want nil", err)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("ReadFile() = %v; want nil", err)
		}
		if !strings.Contains(string(raw), `"knock_off"`) || strings.Contains(string(raw), `"severe"`) {
			t.Errorf("the rewritten record = %s; want the post under knock_off and no severe key", raw)
		}
	})

	t.Run("an undecodable record reads as absent and is rewritten fresh", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), "state.json")
		if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
			t.Fatalf("WriteFile() = %v; want nil", err)
		}

		if got, found, err := ReadState(path); err != nil || found {
			t.Fatalf("ReadState() = %+v, %v, %v; want absent and no error", got, found, err)
		}
		if err := UpdateState(path, func(s *State) error {
			s.PID = 3
			return nil
		}); err != nil {
			t.Fatalf("UpdateState() = %v; want nil", err)
		}
		got, found, err := ReadState(path)
		if err != nil || !found || got.PID != 3 {
			t.Errorf("ReadState() = %+v, %v, %v; want the fresh record with pid 3", got, found, err)
		}
	})
}
