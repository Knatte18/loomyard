// local_test.go covers the local form: its entry text, its render and read, and the merge with the committed overview.

package pattern

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestParseLocalEntry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		text string
		want LocalEntry
		// wantErr is a fragment of the refusal;
		// empty means the text parses.
		wantErr string
	}{
		{
			name: "EveryPart",
			text: "## Code\n\n- `PATTERN-a` — When: the rule. (test) — [background](pattern/PATTERN-a.md)\n\n# PATTERN-a\n\n## Why\n\nBecause.\n",
			want: LocalEntry{ID: "PATTERN-a", Topic: "Code", Rule: "When: the rule. (test)", Background: "# PATTERN-a\n\n## Why\n\nBecause."},
		},
		{name: "EntryLineAlone", text: "- `PATTERN-a` — A rule.", want: LocalEntry{ID: "PATTERN-a", Rule: "A rule."}},
		{name: "TopicAlone", text: "## Code\n", wantErr: "no entry line"},
		{name: "BadID", text: "- `PATTERN-Bad_Name` — A rule.", wantErr: "no PATTERN entry line"},
		{name: "ContinuedLine", text: "- `PATTERN-a` — A rule\n  that goes on.", wantErr: "continues onto the next line"},
		{name: "RuleOverTheCap", text: "- `PATTERN-a` — " + strings.Repeat("x", MaxEntryTextChars+1), wantErr: "over the 280 cap"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := ParseLocalEntry(tt.text)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("ParseLocalEntry(%q) error = %v; want one naming %q", tt.text, err, tt.wantErr)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("ParseLocalEntry(%q) = %+v, %v; want %+v", tt.text, got, err, tt.want)
			}
			if again, err := ParseLocalEntry(got.Text()); err != nil || again != got {
				t.Errorf("ParseLocalEntry(%q) = %+v, %v; want the entry its Text came from, %+v", got.Text(), again, err, got)
			}
		})
	}
}

func TestRenderLocal(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	got := RenderLocal([]LocalEntry{
		{ID: "PATTERN-a", Topic: "Code", Rule: "Rule a.", Background: "# PATTERN-a\n\nWhy a."},
		{ID: "PATTERN-b", Topic: "Docs", Rule: "Rule b. (test)", Background: "See [a](#pattern-a), [its file](pattern/PATTERN-a.md#top), [c](#pattern-c), [own](#pattern-b) and [below](#below).\n" +
			"See [`x`](docs/x.md#y \"X\"), [site](https://example.com/y) and `[code](docs/x.md)`.\n" +
			"See [angle](<docs/x.md>), [colon](docs/a:b.md#c:d) and [ref].\n\n[ref]: docs/x.md\n[^note]: docs/x.md\n[Why]: docs decide.\n\n" +
			"`` ` `` keeps [y](docs/y.md), then `a wrapped\nspan` and [z](docs/z.md) in `z`.\n- A ` alone.\n- [w](docs/w.md) and `w`.\n\n```\n[fenced](docs/x.md)\n```"},
		{ID: "PATTERN-c", Topic: "Code", Rule: "Rule c."},
		{ID: "PATTERN-d", Rule: "Rule d."},
	})
	want := []LocalFile{
		{Path: "PATTERN.local.md", Text: "# Local PATTERN entries\n\n" +
			"- `PATTERN-d` — Rule d.\n\n" +
			"## Code\n\n- `PATTERN-a` — Rule a. — [background](pattern.local/PATTERN-a.md)\n- `PATTERN-c` — Rule c.\n\n" +
			"## Docs\n\n- `PATTERN-b` — Rule b. (test) — [background](pattern.local/PATTERN-b.md)\n"},
		{Path: "pattern.local/PATTERN-a.md", Text: "# PATTERN-a\n\nWhy a.\n"},
		{Path: "pattern.local/PATTERN-b.md", Text: "# PATTERN-b\n\n" +
			"See [a](PATTERN-a.md), [its file](PATTERN-a.md#top), [c](#pattern-c), [own](#pattern-b) and [below](#below).\n" +
			"See [`x`](../docs/x.md#y \"X\"), [site](https://example.com/y) and `[code](docs/x.md)`.\n" +
			"See [angle](<../docs/x.md>), [colon](../docs/a:b.md#c:d) and [ref].\n\n[ref]: ../docs/x.md\n[^note]: docs/x.md\n[Why]: docs decide.\n\n" +
			"`` ` `` keeps [y](../docs/y.md), then `a wrapped\nspan` and [z](../docs/z.md) in `z`.\n- A ` alone.\n- [w](../docs/w.md) and `w`.\n\n```\n[fenced](docs/x.md)\n```\n"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("RenderLocal() = %q; want %q", got, want)
	}
}

func TestReadRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const marker = "<!-- rendered -->\n\n"
	tests := []struct {
		name string
		// files maps a path below the worktree root to its content;
		// the anchor is the directory sub.
		files map[string]string
		want  string
	}{
		{"Neither", nil, ""},
		{"CommittedAlone", map[string]string{"PATTERN.md": "committed, unread format\n"}, "committed, unread format\n"},
		{
			"LocalAloneLeavesTheBackgroundsOut",
			map[string]string{"sub/PATTERN.local.md": marker + "# L\n\n- `PATTERN-a` — a.\n\n# PATTERN-a\n\nWhy.\n"},
			"# L\n\n- `PATTERN-a` — a.\n",
		},
		{
			"BothWithTheCommittedTextWinning",
			map[string]string{
				"PATTERN.md":           "# PATTERN\n\n- `PATTERN-a` — committed.\n",
				"sub/PATTERN.local.md": marker + "# L\n\n- `PATTERN-a` — local.\n- `PATTERN-b` — b.\n",
			},
			"# PATTERN\n\n- `PATTERN-a` — committed.\n\n# L\n\n- `PATTERN-b` — b.\n",
		},
		{
			"LocalHoldingOnlyCommittedEntriesAddsNothing",
			map[string]string{
				"PATTERN.md":           "- `PATTERN-a` — committed.\n",
				"sub/PATTERN.local.md": marker + "# L\n\n- `PATTERN-a` — local.\n",
			},
			"- `PATTERN-a` — committed.\n",
		},
		{"LocalAtTheRootIsNotRead", map[string]string{"PATTERN.local.md": marker + "- `PATTERN-a` — a.\n"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeTree(t, root, tt.files)
			got, err := ReadRules(filepath.Join(root, "sub"), root)
			if err != nil || string(got) != tt.want {
				t.Errorf("ReadRules() = %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func TestCommittedEntries(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const overview = "# PATTERN\n\nIntro.\n\n## Code\n\n- `PATTERN-a` — Rule a. (test) — [background](pattern/PATTERN-a.md)\n- `PATTERN-b` — Rule b.\n"
	tests := []struct {
		name    string
		files   map[string]string
		want    []LocalEntry
		wantErr string
	}{
		{name: "NoCommittedForm"},
		{
			name:  "TopicsAndBackgrounds",
			files: map[string]string{"PATTERN.md": overview, "pattern/PATTERN-a.md": "# PATTERN-a\n\nWhy a.\n"},
			want: []LocalEntry{
				{ID: "PATTERN-a", Topic: "Code", Rule: "Rule a. (test)", Background: "# PATTERN-a\n\nWhy a."},
				{ID: "PATTERN-b", Topic: "Code", Rule: "Rule b."},
			},
		},
		{name: "MissingBackground", files: map[string]string{"PATTERN.md": overview}, wantErr: "background of PATTERN-a"},
		{
			name:  "WrappedEntryIsJoined",
			files: map[string]string{"PATTERN.md": "- `PATTERN-a` — Rule\n  a wrapped.\n"},
			want:  []LocalEntry{{ID: "PATTERN-a", Rule: "Rule a wrapped."}},
		},
		{name: "MalformedEntryLine", files: map[string]string{"PATTERN.md": "- not an entry\n"}, wantErr: "PATTERN.md line 1"},
		{
			name: "BackgroundFollowsItsLinkAndItsRelativeLinksResolveFromTheAnchor",
			files: map[string]string{
				"PATTERN.md":     "- `PATTERN-a` — Rule a. — [background](notes/why-a.md)\n",
				"notes/why-a.md": "Why a. See [PATTERN-b](PATTERN-b.md#top), [research](../docs/research/x.md \"Research\"), [site](https://example.com/y) and [below](#below).\n\n[ref]: ../docs/x.md\n",
			},
			want: []LocalEntry{{
				ID:         "PATTERN-a",
				Rule:       "Rule a.",
				Background: "Why a. See [PATTERN-b](#pattern-b), [research](docs/research/x.md \"Research\"), [site](https://example.com/y) and [below](#below).\n\n[ref]: docs/x.md",
			}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeTree(t, root, tt.files)
			got, err := CommittedEntries(root, root)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("CommittedEntries() error = %v; want one naming %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("CommittedEntries() = %+v, %v; want %+v", got, err, tt.want)
			}
		})
	}
}

// writeTree writes each file of files, keyed by its slash path below root.
func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
