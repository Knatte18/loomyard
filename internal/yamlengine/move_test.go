// `move_test.go` tests `AreaLeafMoves`, `MoveBetween` and `MoveKeys`:
// where an old key's value and comments land,
// and which old keys are dropped.

package yamlengine_test

import (
	"maps"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

func TestMoveBetween(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const nested = "tapestry:\n    plan:\n        max_bounces: 2\n    parts: [a, b]\nother: 1\n"
	areaTable := map[string]string{
		"tapestry.parts":            "arras.parts",
		"tapestry.plan.max_bounces": "arras.plan.max_bounces",
	}
	tests := []struct {
		name       string
		from       string
		to         string
		area       string
		newArea    string
		scalarLeaf string
		// drop maps every leaf of the area to the empty path.
		drop      bool
		wantTable map[string]string
		wantFrom  string
		wantTo    string
		changes   []yamlengine.Move
		wantErr   bool
	}{
		{
			name:      "an area with nested and list leaves moves into an empty document",
			from:      nested,
			area:      "tapestry",
			newArea:   "arras",
			wantTable: areaTable,
			wantFrom:  "other: 1\n",
			wantTo:    "arras:\n    parts: [a, b]\n    plan:\n        max_bounces: 2\n",
			changes: []yamlengine.Move{
				{Old: "tapestry.parts", New: "arras.parts", Outcome: yamlengine.MoveDone},
				{Old: "tapestry.plan.max_bounces", New: "arras.plan.max_bounces", Outcome: yamlengine.MoveDone},
			},
		},
		{
			name:      "a leaf whose new path is set is dropped and the others move beside it",
			from:      nested,
			to:        "arras:\n    plan:\n        max_bounces: 5\n",
			area:      "tapestry",
			newArea:   "arras",
			wantTable: areaTable,
			wantFrom:  "other: 1\n",
			wantTo:    "arras:\n    plan:\n        max_bounces: 5\n    parts: [a, b]\n",
			changes: []yamlengine.Move{
				{Old: "tapestry.parts", New: "arras.parts", Outcome: yamlengine.MoveDone},
				{Old: "tapestry.plan.max_bounces", New: "arras.plan.max_bounces", Outcome: yamlengine.MoveDroppedNewSet},
			},
		},
		{
			name:       "a scalar area lands at the scalar leaf under the new area",
			from:       "loom:\n    discussion: opus\n    keep: 1\n",
			area:       "loom.discussion",
			newArea:    "motif.discussion",
			scalarLeaf: "model",
			wantTable:  map[string]string{"loom.discussion": "motif.discussion.model"},
			wantFrom:   "loom:\n    keep: 1\n",
			wantTo:     "motif:\n    discussion:\n        model: opus\n",
			changes:    []yamlengine.Move{{Old: "loom.discussion", New: "motif.discussion.model", Outcome: yamlengine.MoveDone}},
		},
		{
			name:      "a null leaf is dropped and a document with no landed leaf stays byte for byte",
			from:      "tapestry:\n    plan:\n",
			to:        "arras:\n  x: 1\n",
			area:      "tapestry",
			newArea:   "arras",
			wantTable: map[string]string{"tapestry.plan": "arras.plan"},
			wantFrom:  "",
			wantTo:    "arras:\n  x: 1\n",
			changes:   []yamlengine.Move{{Old: "tapestry.plan", New: "arras.plan", Outcome: yamlengine.MoveDroppedNull}},
		},
		{
			name:      "an emptied from returns zero bytes",
			from:      "tapestry:\n    plan: 1\n",
			area:      "tapestry",
			newArea:   "arras",
			wantTable: map[string]string{"tapestry.plan": "arras.plan"},
			wantFrom:  "",
			wantTo:    "arras:\n    plan: 1\n",
			changes:   []yamlengine.Move{{Old: "tapestry.plan", New: "arras.plan", Outcome: yamlengine.MoveDone}},
		},
		{
			name:      "a scalar old leaf whose new path is an area in the target is dropped as set",
			from:      "tapestry:\n    plan: opus\n",
			to:        "arras:\n    plan:\n        max_bounces: 5\n",
			area:      "tapestry",
			newArea:   "arras",
			wantTable: map[string]string{"tapestry.plan": "arras.plan"},
			wantFrom:  "",
			wantTo:    "arras:\n    plan:\n        max_bounces: 5\n",
			changes:   []yamlengine.Move{{Old: "tapestry.plan", New: "arras.plan", Outcome: yamlengine.MoveDroppedNewSet}},
		},
		{
			name:      "every leaf of a dropped area is removed, a null or non-null one, and nothing lands",
			from:      "tapestry:\n    plan: 1\n    parts:\nother: 1\n",
			to:        "arras:\n    x: 1\n",
			area:      "tapestry",
			newArea:   "arras",
			drop:      true,
			wantTable: map[string]string{"tapestry.parts": "", "tapestry.plan": ""},
			wantFrom:  "other: 1\n",
			wantTo:    "arras:\n    x: 1\n",
			changes: []yamlengine.Move{
				{Old: "tapestry.parts", New: "", Outcome: yamlengine.MoveDropped},
				{Old: "tapestry.plan", New: "", Outcome: yamlengine.MoveDropped},
			},
		},
		{
			name:      "an absent area changes nothing",
			from:      "other: 1\n",
			area:      "tapestry",
			newArea:   "arras",
			wantTable: map[string]string{},
			wantFrom:  "other: 1\n",
		},
		{name: "a non-mapping on the new path is refused", from: "tapestry:\n    plan: 1\n", to: "arras: 5\n", area: "tapestry", newArea: "arras", wantErr: true},
		{name: "an unparseable from is refused", from: "tapestry: [unclosed\n", area: "tapestry", newArea: "arras", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			table, err := yamlengine.AreaLeafMoves([]byte(tt.from), nil, tt.area, tt.newArea, tt.scalarLeaf)
			if tt.drop {
				for old := range table {
					table[old] = ""
				}
			}
			var gotFrom, gotTo []byte
			var changes []yamlengine.Move
			if err == nil {
				gotFrom, gotTo, changes, err = yamlengine.MoveBetween([]byte(tt.from), []byte(tt.to), table)
			}
			if tt.wantErr {
				if err == nil {
					t.Fatalf("AreaLeafMoves and MoveBetween over %q and %q = nil error; want an error", tt.from, tt.to)
				}
				return
			}
			if err != nil {
				t.Fatalf("AreaLeafMoves and MoveBetween over %q and %q = %v; want nil", tt.from, tt.to, err)
			}
			if !maps.Equal(table, tt.wantTable) {
				t.Errorf("AreaLeafMoves(%q) = %v; want %v", tt.from, table, tt.wantTable)
			}
			if string(gotFrom) != tt.wantFrom {
				t.Errorf("MoveBetween(%q, %q) from = %q; want %q", tt.from, tt.to, gotFrom, tt.wantFrom)
			}
			if string(gotTo) != tt.wantTo {
				t.Errorf("MoveBetween(%q, %q) to = %q; want %q", tt.from, tt.to, gotTo, tt.wantTo)
			}
			if !slices.Equal(changes, tt.changes) {
				t.Errorf("MoveBetween(%q, %q) changes = %v; want %v", tt.from, tt.to, changes, tt.changes)
			}

			again, againTo, againChanges, err := yamlengine.MoveBetween(gotFrom, gotTo, table)
			if err != nil || string(again) != string(gotFrom) || string(againTo) != string(gotTo) || len(againChanges) != 0 {
				t.Errorf("second MoveBetween = %q, %q, %v, %v; want both unchanged", again, againTo, againChanges, err)
			}
		})
	}

	t.Run("a flow-style area under a prefix moves inside one document and leaves no empty parent", func(t *testing.T) {
		t.Parallel()
		const document = "block:\n    loom: {discussion: {max_bounces: 0}}\n"
		table, err := yamlengine.AreaLeafMoves([]byte(document), []string{"block"}, "loom.discussion", "motif.discussion", "")
		if err != nil {
			t.Fatalf("AreaLeafMoves(%q) = %v; want nil", document, err)
		}
		wantTable := map[string]string{"loom.discussion.max_bounces": "motif.discussion.max_bounces"}
		if !maps.Equal(table, wantTable) {
			t.Fatalf("AreaLeafMoves(%q) = %v; want %v", document, table, wantTable)
		}
		got, _, err := yamlengine.MoveKeys([]byte(document), []string{"block"}, table)
		if err != nil {
			t.Fatalf("MoveKeys(%q) = %v; want nil", document, err)
		}
		const want = "block:\n    motif:\n        discussion:\n            max_bounces: 0\n"
		if string(got) != want {
			t.Errorf("MoveKeys(%q) = %q; want %q", document, got, want)
		}
	})
}

func TestMoveKeys(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	discussion := map[string]string{"discussion": "discussion.model"}
	flat := map[string]string{"old": "area.new"}
	tests := []struct {
		name     string
		existing string
		prefix   []string
		moves    map[string]string
		want     string
		changes  []yamlengine.Move
		wantErr  bool
	}{
		{
			name:     "an alias moved ahead of its anchor holds a copy of the value",
			existing: "code_max_bounces: &n 2\ncode_hard_max_bounces: *n\n",
			moves:    map[string]string{"code_max_bounces": "code.max_bounces", "code_hard_max_bounces": "code.hard_max_bounces"},
			want:     "code:\n    hard_max_bounces: 2\n    max_bounces: &n 2\n",
			changes: []yamlengine.Move{
				{Old: "code_hard_max_bounces", New: "code.hard_max_bounces", Outcome: yamlengine.MoveDone},
				{Old: "code_max_bounces", New: "code.max_bounces", Outcome: yamlengine.MoveDone},
			},
		},
		{
			name:     "a flat key moves under a new area beside a key the area holds",
			existing: "code_max_bounces: 2\ncode:\n    auto_accept: true\n",
			moves:    map[string]string{"code_max_bounces": "code.max_bounces"},
			want:     "code:\n    auto_accept: true\n    max_bounces: 2\n",
			changes:  []yamlengine.Move{{Old: "code_max_bounces", New: "code.max_bounces", Outcome: yamlengine.MoveDone}},
		},
		{
			name:     "a scalar under the area's own name moves into the area",
			existing: "discussion: sonnet[medium]\n",
			moves:    discussion,
			want:     "discussion:\n    model: sonnet[medium]\n",
			changes:  []yamlengine.Move{{Old: "discussion", New: "discussion.model", Outcome: yamlengine.MoveDone}},
		},
		{
			name:     "a mapping under the area's own name is the new area and stays",
			existing: "discussion:\n  model: x\n",
			moves:    discussion,
			want:     "discussion:\n  model: x\n",
		},
		{
			name:     "the area's own key moves before a key sorting ahead of it moves into the area",
			existing: "part_writer: w\nparts: m\n",
			moves:    map[string]string{"part_writer": "parts.writer", "parts": "parts.model"},
			want:     "parts:\n    model: m\n    writer: w\n",
			changes: []yamlengine.Move{
				{Old: "part_writer", New: "parts.writer", Outcome: yamlengine.MoveDone},
				{Old: "parts", New: "parts.model", Outcome: yamlengine.MoveDone},
			},
		},
		{
			name:     "a null old key is dropped",
			existing: "old:\nkeep: 1\n",
			moves:    flat,
			want:     "keep: 1\n",
			changes:  []yamlengine.Move{{Old: "old", New: "area.new", Outcome: yamlengine.MoveDroppedNull}},
		},
		{
			name:     "an old key mapped to the empty path is dropped whatever it holds",
			existing: "old: 1\nnull_old:\nkeep: 2\n",
			moves:    map[string]string{"old": "", "null_old": ""},
			want:     "keep: 2\n",
			changes: []yamlengine.Move{
				{Old: "null_old", New: "", Outcome: yamlengine.MoveDropped},
				{Old: "old", New: "", Outcome: yamlengine.MoveDropped},
			},
		},
		{
			name:     "the new path's value wins over the old key's",
			existing: "old: 1\narea:\n    new: 2\n",
			moves:    flat,
			want:     "area:\n    new: 2\n",
			changes:  []yamlengine.Move{{Old: "old", New: "area.new", Outcome: yamlengine.MoveDroppedNewSet}},
		},
		{
			name:     "a moved key keeps its comments and its neighbours keep theirs",
			existing: "first: 1 # one\n# about old\nold: 2 # two\n# about last\nlast: 3\n",
			moves:    flat,
			want:     "first: 1 # one\n# about last\nlast: 3\narea:\n    # about old\n    new: 2 # two\n",
			changes:  []yamlengine.Move{{Old: "old", New: "area.new", Outcome: yamlengine.MoveDone}},
		},
		{
			name:     "a prefix moves only the keys below it",
			existing: "old: 1\nrecipes:\n    loom:\n        old: 2\n",
			prefix:   []string{"recipes", "loom"},
			moves:    flat,
			want:     "old: 1\nrecipes:\n    loom:\n        area:\n            new: 2\n",
			changes:  []yamlengine.Move{{Old: "old", New: "area.new", Outcome: yamlengine.MoveDone}},
		},
		{
			name:     "an absent prefix changes nothing",
			existing: "old: 1\n",
			prefix:   []string{"recipes", "loom"},
			moves:    flat,
			want:     "old: 1\n",
		},
		{name: "an unparseable document is refused", existing: "old: [unclosed\n", moves: flat, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, changes, err := yamlengine.MoveKeys([]byte(tt.existing), tt.prefix, tt.moves)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("MoveKeys(%q) = %q; want an error", tt.existing, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("MoveKeys(%q) = %v; want nil", tt.existing, err)
			}
			if string(got) != tt.want {
				t.Errorf("MoveKeys(%q) = %q; want %q", tt.existing, got, tt.want)
			}
			if !slices.Equal(changes, tt.changes) {
				t.Errorf("MoveKeys(%q) changes = %v; want %v", tt.existing, changes, tt.changes)
			}

			again, changes, err := yamlengine.MoveKeys(got, tt.prefix, tt.moves)
			if err != nil || string(again) != string(got) || len(changes) != 0 {
				t.Errorf("second MoveKeys = %q, %v, %v; want %q unchanged", again, changes, err, got)
			}
		})
	}

	for outcome, want := range map[yamlengine.MoveOutcome]string{
		yamlengine.MoveDone:          "moved loom.old to loom.new",
		yamlengine.MoveDroppedNull:   "dropped loom.old, which was null",
		yamlengine.MoveDroppedNewSet: "dropped loom.old, since loom.new is set",
		yamlengine.MoveDropped:       "dropped loom.old, which no loader reads",
	} {
		if got := (yamlengine.Move{Outcome: outcome}).Line("loom.old", "loom.new"); got != want {
			t.Errorf("Move{Outcome: %q}.Line() = %q; want %q", outcome, got, want)
		}
	}
}
