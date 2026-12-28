// state_test.go tests WriteJSON's round trip and file layout, the handling of a corrupt file
// and the unknown keys a write keeps.

package state_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// sample holds a name and a number.
type sample struct {
	Name string
	N    int
}

//testtiming:keep pins the two-space indentation and the data-plus-lock-only directory layout, which no covering test asserts
func TestWriteJSON_RoundTripOverwriteAndLayout(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tmpDir := t.TempDir()
	path := filepath.Join(tmpDir, "state.json")
	lockPath := path + ".lock"

	orig := sample{Name: "test", N: 42}
	if err := state.WriteJSON(path, lockPath, orig); err != nil {
		t.Fatalf("WriteJSON() error: %v", err)
	}

	got, found, err := state.ReadJSON[sample](path, lockPath)
	if err != nil {
		t.Fatalf("ReadJSON() error: %v", err)
	}
	if !found {
		t.Fatal("ReadJSON() found = false; want true")
	}
	if got != orig {
		t.Errorf("ReadJSON() = %+v; want %+v", got, orig)
	}

	replacement := sample{Name: "second", N: 2}
	if err := state.WriteJSON(path, lockPath, replacement); err != nil {
		t.Fatalf("second WriteJSON() error: %v", err)
	}
	got, found, err = state.ReadJSON[sample](path, lockPath)
	if err != nil {
		t.Fatalf("ReadJSON() after overwrite error: %v", err)
	}
	if !found {
		t.Fatal("ReadJSON() after overwrite found = false; want true")
	}
	if got != replacement {
		t.Errorf("ReadJSON() after overwrite = %+v; want %+v", got, replacement)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error: %v", err)
	}
	wantData, _ := json.MarshalIndent(replacement, "", "  ")
	if string(data) != string(wantData) {
		t.Errorf("JSON formatting mismatch:\ngot:\n%s\nwant:\n%s", string(data), string(wantData))
	}

	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		t.Fatalf("ReadDir() error: %v", err)
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	if want := []string{"state.json", "state.json.lock"}; !slices.Equal(names, want) {
		t.Errorf("directory entries = %v; want exactly %v", names, want)
	}
}

//testtiming:keep named by internal/loomcli's smoke test as the lenient read's decode-failure pin
func TestCorruptFile(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tmpDir := t.TempDir()
	path := filepath.Join(tmpDir, "corrupt.json")
	lockPath := path + ".lock"

	corrupt := []byte("{not json")
	if err := os.WriteFile(path, corrupt, 0o644); err != nil {
		t.Fatalf("setup: WriteFile() error: %v", err)
	}

	_, _, err := state.ReadJSON[sample](path, lockPath)
	if err == nil {
		t.Fatal("ReadJSON() on corrupt file error = nil; want non-nil")
	}
	if !errors.Is(err, state.ErrDecode) {
		t.Errorf("ReadJSON() on corrupt file error = %v; want errors.Is(err, ErrDecode)", err)
	}

	mutateCalled := false
	uerr := state.UpdateJSON(path, lockPath, func(cur sample, found bool) (sample, error) {
		mutateCalled = true
		return cur, nil
	})
	if !errors.Is(uerr, state.ErrDecode) {
		t.Errorf("UpdateJSON() on corrupt file error = %v; want errors.Is(err, ErrDecode)", uerr)
	}
	if mutateCalled {
		t.Error("UpdateJSON() called mutate on a corrupt file; want it to abort before mutate so the file is left untouched")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error: %v", err)
	}
	if string(after) != string(corrupt) {
		t.Errorf("UpdateJSON() modified a corrupt file:\nbefore:\n%s\nafter:\n%s", corrupt, after)
	}
}

func TestWriteJSON_KeepsUnknownKeys(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// old is the file text seeded before the write; want is the text expected after it.
		old, want string
	}{
		{
			name: "a key the type does not declare is kept",
			old:  `{"Name":"a","N":1,"zz":9007199254740993}`,
			want: "{\n  \"Name\": \"b\",\n  \"N\": 2,\n  \"zz\": 9007199254740993\n}",
		},
		{
			name: "a write over a malformed file writes the new value alone",
			old:  `{"Name":`,
			want: "{\n  \"Name\": \"b\",\n  \"N\": 2\n}",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "record.json")
			if err := os.WriteFile(path, []byte(tt.old), 0o644); err != nil {
				t.Fatalf("seed record: %v", err)
			}

			if err := state.WriteJSON(path, path+".lock", sample{Name: "b", N: 2}); err != nil {
				t.Fatalf("WriteJSON() error = %v; want nil", err)
			}

			if got, err := os.ReadFile(path); err != nil || string(got) != tt.want {
				t.Errorf("written file = %s, %v; want %s, nil", got, err, tt.want)
			}
		})
	}
}
