// records_test.go tests the rewrites of a JSON record:
// the keys they keep, and how concurrent and aborted updates behave.

package records_test

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/Knatte18/lymnet/internal/records"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// leaf is the struct that a record nests, points to, maps to and lists.
type leaf struct {
	Name string `json:"name"`
}

// record is the record type under test, with a scalar, a struct, a pointer, a map and a slice field.
type record struct {
	Count   int             `json:"count,omitempty"`
	Nested  leaf            `json:"nested,omitzero"`
	Pointed *leaf           `json:"pointed,omitempty"`
	ByKey   map[string]leaf `json:"by_key,omitempty"`
	List    []leaf          `json:"list,omitempty"`
}

func TestARewriteKeepsTheKeysItDoesNotKnow(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	countOne := func(cur record, _ bool) (record, error) {
		cur.Count = 1
		return cur, nil
	}
	tests := []struct {
		name    string
		old     string
		rewrite func(path, lockPath string) error
		want    string
	}{
		{
			name: "TopLevel_WriteJSON",
			old:  `{"count":7,"top":true}`,
			rewrite: func(path, lockPath string) error {
				return records.WriteJSON(path, lockPath, record{Count: 1})
			},
			want: "{\n  \"count\": 1,\n  \"top\": true\n}",
		},
		{
			name: "NestedStruct",
			old:  `{"nested":{"name":"a","extra":1}}`,
			want: "{\n  \"count\": 1,\n  \"nested\": {\n    \"name\": \"a\",\n    \"extra\": 1\n  }\n}",
		},
		{
			name: "BehindPointer",
			old:  `{"pointed":{"name":"a","extra":1}}`,
			want: "{\n  \"count\": 1,\n  \"pointed\": {\n    \"name\": \"a\",\n    \"extra\": 1\n  }\n}",
		},
		{
			name: "MapValue",
			old:  `{"by_key":{"k":{"name":"a","extra":1}}}`,
			want: "{\n  \"count\": 1,\n  \"by_key\": {\n    \"k\": {\n      \"name\": \"a\",\n      \"extra\": 1\n    }\n  }\n}",
		},
		{
			name: "ListElement",
			old:  `{"list":[{"name":"a","extra":1}]}`,
			want: "{\n  \"count\": 1,\n  \"list\": [\n    {\n      \"name\": \"a\",\n      \"extra\": 1\n    }\n  ]\n}",
		},
		{
			name: "ElementUpdatedInPlace",
			old:  `{"list":[{"name":"a","lost":1},{"name":"b","kept":2}]}`,
			rewrite: func(path, lockPath string) error {
				return records.UpdateJSON(path, lockPath, func(cur record, _ bool) (record, error) {
					cur.List[0].Name = "c"
					return cur, nil
				})
			},
			want: "{\n  \"list\": [\n    {\n      \"name\": \"c\"\n    },\n" +
				"    {\n      \"name\": \"b\",\n      \"kept\": 2\n    }\n  ]\n}",
		},
		{
			name: "LongNumberKeepsItsDigits",
			old:  `{"big":1234567890123456789}`,
			want: "{\n  \"count\": 1,\n  \"big\": 1234567890123456789\n}",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			path, lockPath := filepath.Join(dir, "record.json"), filepath.Join(dir, "record.lock")
			if err := os.WriteFile(path, []byte(tt.old), 0o600); err != nil {
				t.Fatalf("seed: %v", err)
			}
			rewrite := tt.rewrite
			if rewrite == nil {
				rewrite = func(path, lockPath string) error {
					return records.UpdateJSON(path, lockPath, countOne)
				}
			}

			if err := rewrite(path, lockPath); err != nil {
				t.Fatalf("rewrite: %v", err)
			}

			got, err := os.ReadFile(path)
			if err != nil || string(got) != tt.want {
				t.Errorf("file = %q, %v; want %q, nil", got, err, tt.want)
			}
		})
	}
}

func TestUpdatesAreSerialAndAbortWhole(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	dir := t.TempDir()
	recordDir := filepath.Join(dir, "records")
	path, lockPath := filepath.Join(recordDir, "record.json"), filepath.Join(dir, "locks", "record.lock")

	if _, found, err := records.ReadJSON[record](path, lockPath); found || err != nil {
		t.Fatalf("ReadJSON of nothing = %v, %v; want false, nil", found, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("after the read, ReadDir = %v, %v; want empty, nil", entries, err)
	}

	const writers = 20
	var group sync.WaitGroup
	for range writers {
		group.Go(func() {
			err := records.UpdateJSON(path, lockPath, func(cur record, _ bool) (record, error) {
				cur.Count++
				return cur, nil
			})
			if err != nil {
				t.Errorf("UpdateJSON: %v", err)
			}
		})
	}
	group.Wait()

	got, found, err := records.ReadJSON[record](path, lockPath)
	if err != nil || !found || got.Count != writers {
		t.Fatalf("ReadJSON = %+v, %v, %v; want count %d, true, nil", got, found, err, writers)
	}

	refused := errors.New("refused")
	aborts := []struct {
		name      string
		content   string
		mutateErr error
	}{
		{"Undecodable", "{broken", nil},
		{"MutateError", `{"count":3}`, refused},
	}
	for _, tt := range aborts {
		if err := os.WriteFile(path, []byte(tt.content), 0o600); err != nil {
			t.Fatalf("%s: seed: %v", tt.name, err)
		}

		err := records.UpdateJSON(path, lockPath, func(cur record, _ bool) (record, error) {
			return cur, tt.mutateErr
		})

		if err == nil || (tt.mutateErr != nil && !errors.Is(err, tt.mutateErr)) {
			t.Errorf("%s: UpdateJSON = %v; want an error", tt.name, err)
		}
		if after, readErr := os.ReadFile(path); readErr != nil || string(after) != tt.content {
			t.Errorf("%s: file = %q, %v; want %q, nil", tt.name, after, readErr, tt.content)
		}
		if entries, readErr := os.ReadDir(recordDir); readErr != nil || len(entries) != 1 {
			t.Errorf("%s: ReadDir = %v, %v; want the record alone", tt.name, entries, readErr)
		}
	}
}
