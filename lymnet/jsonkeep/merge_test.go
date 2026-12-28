// merge_test.go tests which keys a merge carries over, for each shape a type can hold.

package jsonkeep_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/Knatte18/lymnet/jsonkeep"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// keepBase holds the optional text Shared, which becomes a top-level key of a record that embeds it.
type keepBase struct {
	Shared string `json:"shared,omitempty"`
}

// keepEntry holds a name and a count.
type keepEntry struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// keepGuarded encodes and decodes itself, so a merge treats it as opaque.
type keepGuarded struct {
	Value string
}

func (g keepGuarded) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Guarded string `json:"guarded"`
	}{g.Value})
}

func (g *keepGuarded) UnmarshalJSON(data []byte) error {
	var fields struct {
		Guarded string `json:"guarded"`
	}
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	g.Value = fields.Guarded
	return nil
}

// keepRecord holds one field of each shape a merge goes into or treats as opaque.
type keepRecord struct {
	keepBase
	Title   string               `json:"title"`
	Entries []keepEntry          `json:"entries,omitempty"`
	ByName  map[string]keepEntry `json:"by_name,omitempty"`
	Pointer *keepEntry           `json:"pointer,omitempty"`
	Free    any                  `json:"free,omitempty"`
	Guarded *keepGuarded         `json:"guarded,omitempty"`
	Raw     json.RawMessage      `json:"raw,omitempty"`
}

func TestMergeKeepsUnknownKeys(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// old is the text the new value is decoded from, then changed and merged with; want is the merged text.
		old, want string
		change    func(record *keepRecord)
	}{
		{
			name: "an appended entry keeps the unknown keys of the file and of the entry left alone",
			old:  `{"title":"T","entries":[{"name":"a","count":1,"zz_entry":9007199254740993}],"zz_top":{"k":[1,2]}}`,
			want: `{"title":"T","entries":[{"name":"a","count":1,"zz_entry":9007199254740993},{"name":"b","count":2}],"zz_top":{"k":[1,2]}}`,
			change: func(record *keepRecord) {
				record.Entries = append(record.Entries, keepEntry{Name: "b", Count: 2})
			},
		},
		{
			name: "an indented old text with a changed known field keeps both unknown keys",
			old:  "{\n  \"title\": \"T\",\n  \"entries\": [\n    {\"name\": \"a\", \"count\": 1, \"zz_entry\": 1}\n  ],\n  \"zz_top\": true\n}\n",
			want: `{"title":"U","entries":[{"name":"a","count":1,"zz_entry":1}],"zz_top":true}`,
			change: func(record *keepRecord) {
				record.Title = "U"
			},
		},
		{
			name: "an entry updated in place drops its unknown key and its neighbour keeps its own",
			old:  `{"title":"T","entries":[{"name":"a","count":1,"zz":1},{"name":"b","count":2,"zz":2}]}`,
			want: `{"title":"T","entries":[{"name":"a","count":5},{"name":"b","count":2,"zz":2}]}`,
			change: func(record *keepRecord) {
				record.Entries[0].Count = 5
			},
		},
		{
			name: "removing entry 0 keeps the unknown key of the entry that moved to index 0",
			old:  `{"title":"T","entries":[{"name":"a","count":1,"zz":1},{"name":"b","count":2,"zz":2}]}`,
			want: `{"title":"T","entries":[{"name":"b","count":2,"zz":2}]}`,
			change: func(record *keepRecord) {
				record.Entries = record.Entries[1:]
			},
		},
		{
			name: "a map value replaced under the same key keeps its unknown key and a new key gets none",
			old:  `{"title":"T","by_name":{"x":{"name":"x","count":1,"zz":1}}}`,
			want: `{"title":"T","by_name":{"x":{"name":"x2","count":3,"zz":1},"y":{"name":"y","count":0}}}`,
			change: func(record *keepRecord) {
				record.ByName["x"] = keepEntry{Name: "x2", Count: 3}
				record.ByName["y"] = keepEntry{Name: "y"}
			},
		},
		{
			name: "a case-variant of a declared key is written once under the declared name",
			old:  `{"Title":"Old"}`,
			want: `{"title":"New"}`,
			change: func(record *keepRecord) {
				record.Title = "New"
			},
		},
		{
			name: "a promoted field of the embedded struct is declared and written once",
			old:  `{"shared":"s1","title":"T","zz":1}`,
			want: `{"shared":"s2","title":"T","zz":1}`,
			change: func(record *keepRecord) {
				record.Shared = "s2"
			},
		},
		{
			name: "extra keys inside the any, Marshaler and RawMessage fields are not carried",
			old:  `{"title":"T","free":{"a":1,"zz":2},"guarded":{"guarded":"g","zz":3},"raw":{"a":1,"zz":4}}`,
			want: `{"title":"T","free":{"a":2},"guarded":{"guarded":"h"},"raw":{"a":2}}`,
			change: func(record *keepRecord) {
				record.Free = map[string]any{"a": 2}
				record.Guarded = &keepGuarded{Value: "h"}
				record.Raw = json.RawMessage(`{"a":2}`)
			},
		},
		{
			name: "the pointer-to-struct field keeps its unknown key",
			old:  `{"title":"T","pointer":{"name":"p","count":1,"zz":1}}`,
			want: `{"title":"T","pointer":{"name":"p","count":2,"zz":1}}`,
			change: func(record *keepRecord) {
				record.Pointer.Count = 2
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var record keepRecord
			if err := json.Unmarshal([]byte(tt.old), &record); err != nil {
				t.Fatalf("decode old: %v", err)
			}
			tt.change(&record)
			changed, err := json.Marshal(record)
			if err != nil {
				t.Fatalf("encode the changed record: %v", err)
			}

			got := jsonkeep.Merge(reflect.TypeFor[keepRecord](), []byte(tt.old), changed)

			if string(got) != tt.want {
				t.Errorf("Merge() = %s; want %s", got, tt.want)
			}
		})
	}
}
