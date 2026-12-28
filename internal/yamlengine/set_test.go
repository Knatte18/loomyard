// set_test.go tests SetEntries: the YAML it merges and the input it refuses.
// It also holds the shaped open maps and the integer check that the tests of the sets share.

package yamlengine

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// shapedTier is the decode type that a shaped open map takes its shape from.
type shapedTier struct {
	Command    string            `yaml:"command"`
	TimeoutMin *int              `yaml:"timeout_min"`
	Covers     []int             `yaml:"covers"`
	Env        map[string]string `yaml:"env"`
	Slots      yaml.Node         `yaml:"slots"`
	Plain      string
	Retries    int    `yaml:"retries,omitempty"`
	Hidden     string `yaml:"-"`
	secret     string
}

// The unexported field is declared only to be left out of the shape, and this line keeps it used.
var _ = shapedTier{secret: ""}

// shapedOpenMaps shapes tiers as a mapping of names to shapedTier entries and build as one shapedTier.
var shapedOpenMaps = map[string]*Shape{"tiers": ShapeOf(map[string]shapedTier{}), "build": ShapeOf(shapedTier{})}

// intPointer returns a pointer to an int holding v.
func intPointer(v int) *int { return &v }

// assertDecodesAsInts fails unless merged decodes each key of want into an *int equal to want's entry, nil included.
func assertDecodesAsInts(t *testing.T, merged []byte, want map[string]*int) {
	t.Helper()
	if want == nil {
		return
	}
	var got map[string]*int
	if err := yaml.Unmarshal(merged, &got); err != nil {
		t.Fatalf("decode %q: %v", merged, err)
	}
	for key, wantValue := range want {
		gotValue, present := got[key]
		switch {
		case !present:
			t.Errorf("%q does not hold %q", merged, key)
		case (gotValue == nil) != (wantValue == nil), gotValue != nil && *gotValue != *wantValue:
			t.Errorf("%s decodes as %v; want %v", key, gotValue, wantValue)
		}
	}
}

func TestSetEntries(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const existing = "# head\nlight:\n  loom: {plan_max_bounces: 1}\n# about docs\ndocs:\n  darn: {writer: sonnet}\n"
	tests := []struct {
		name     string
		existing string
		pairs    []KV
		want     string
		wantErr  []string
	}{
		{
			name:     "a new entry is appended",
			existing: existing,
			pairs:    []KV{{Key: "wide", Value: `{"darn":{"review_max_bounces":2}}`}},
			want:     "# head\nlight:\n    loom: {plan_max_bounces: 1}\n# about docs\ndocs:\n    darn: {writer: sonnet}\nwide:\n    darn: {review_max_bounces: 2}\n",
		},
		{
			name:     "an existing entry is replaced whole",
			existing: existing,
			pairs:    []KV{{Key: "docs", Value: `{"loom":{"merge_max_bounces":1}}`}},
			want:     "# head\nlight:\n    loom: {plan_max_bounces: 1}\n# about docs\ndocs:\n    loom: {merge_max_bounces: 1}\n",
		},
		{
			name:  "a string needing quotes stays a string",
			pairs: []KV{{Key: "docs", Value: `{"darn":{"writer":"sonnet[medium]","note":"2"}}`}},
			want:  "docs:\n    darn: {writer: 'sonnet[medium]', note: \"2\"}\n",
		},
		{
			name:  "an empty document takes the entry",
			pairs: []KV{{Key: "light", Value: `{}`}},
			want:  "light: {}\n",
		},
		{
			name:     "a value that is not a JSON object is refused",
			existing: existing,
			pairs:    []KV{{Key: "light", Value: `[1]`}},
			wantErr:  []string{"light", "JSON object", "light.<key>.<key>=1"},
		},
		{
			name:     "an empty name is refused",
			existing: existing,
			pairs:    []KV{{Key: "", Value: `{}`}},
			wantErr:  []string{"entry name"},
		},
		{
			name:     "a dotted key sets one value inside an entry and keeps the rest",
			existing: existing,
			pairs:    []KV{{Key: "docs.darn.writer", Value: "opus"}},
			want:     "# head\nlight:\n    loom: {plan_max_bounces: 1}\n# about docs\ndocs:\n    darn: {writer: opus}\n",
		},
		{
			name:  "a dotted key creates the mappings it lacks and writes a number as a number",
			pairs: []KV{{Key: "docs.darn.loom.code_max_bounces", Value: "0"}},
			want:  "docs:\n    darn:\n        loom:\n            code_max_bounces: 0\n",
		},
		{
			name:  "a dotted value that is no number stays a string, and an empty value is an empty string",
			pairs: []KV{{Key: "docs.darn.writer", Value: "sonnet[medium]"}, {Key: "docs.darn.fan", Value: ""}},
			want:  "docs:\n    darn:\n        writer: sonnet[medium]\n        fan: \"\"\n",
		},
		{
			name:  "a dotted value starting with a brace is a mapping at the key's own depth",
			pairs: []KV{{Key: "docs.darn", Value: `{"loom":{"code_max_bounces":0}}`}},
			want:  "docs:\n    darn:\n        loom: {code_max_bounces: 0}\n",
		},
		{
			name:  "a dotted value starting with a bracket is a flow list",
			pairs: []KV{{Key: "docs.darn.fan", Value: "[a, b]"}},
			want:  "docs:\n    darn:\n        fan: [a, b]\n",
		},
		{
			name:    "a dotted value with a malformed flow mapping is refused",
			pairs:   []KV{{Key: "docs.darn", Value: "{a: 1"}},
			wantErr: []string{"docs.darn", "double-quote"},
		},
		{
			name:  "a dotted boolean and null keep their own tags",
			pairs: []KV{{Key: "docs.darn.on", Value: "true"}, {Key: "docs.darn.x", Value: "null"}},
			want:  "docs:\n    darn:\n        on: true\n        x: null\n",
		},
		{
			name:     "a dotted key over a null entry creates the mapping",
			existing: "docs:\n  darn:\n",
			pairs:    []KV{{Key: "docs.darn.writer", Value: "opus"}},
			want:     "docs:\n    darn:\n        writer: opus\n",
		},
		{
			name:     "a dotted key over a leaf keeps the leaf's line comment",
			existing: "docs:\n  darn:\n    writer: sonnet # the writer\n",
			pairs:    []KV{{Key: "docs.darn.writer", Value: "opus"}},
			want:     "docs:\n    darn:\n        writer: opus # the writer\n",
		},
		{
			name:     "a dotted key through a scalar is refused",
			existing: "docs:\n  darn: sonnet\n",
			pairs:    []KV{{Key: "docs.darn.writer", Value: "opus"}},
			wantErr:  []string{"docs.darn", "not a map", "docs.darn.writer"},
		},
		{
			name:     "a dotted key with an empty segment is refused",
			existing: existing,
			pairs:    []KV{{Key: "docs..writer", Value: "opus"}},
			wantErr:  []string{"docs..writer", "empty segment"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := SetEntries([]byte(tt.existing), tt.pairs)
			if tt.wantErr != nil {
				if err == nil {
					t.Fatalf("SetEntries() = %q; want an error", got)
				}
				for _, want := range tt.wantErr {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("SetEntries() error = %q; want it to name %q", err, want)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("SetEntries() error = %v", err)
			}
			if string(got) != tt.want {
				t.Errorf("SetEntries() = %q; want %q", got, tt.want)
			}
		})
	}
}
