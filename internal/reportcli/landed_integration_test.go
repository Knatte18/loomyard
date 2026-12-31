// landed_integration_test.go drives `lym report landed` over a hub holding two real archive tags.
// The hub is anchored in a subdirectory.

package reportcli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// describePath summarises what sits at path: absent, a symlink, a file, or a directory with its sorted entry names.
func describePath(t *testing.T, path string) string {
	t.Helper()

	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return "absent"
	}
	if err != nil {
		t.Fatalf("Lstat %s: %v", path, err)
	}
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		return "symlink"
	case !info.IsDir():
		return "file"
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		t.Fatalf("ReadDir %s: %v", path, err)
	}
	names := make([]string, len(entries))
	for i, entry := range entries {
		names[i] = entry.Name()
	}
	sort.Strings(names)
	return "dir " + strings.Join(names, ",")
}

func TestLandedVerb(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "backend", Pairs: []string{hubforge.TemplatePairSlug}})
	slug := hubforge.TemplatePairSlug
	pairRecords := filepath.Join(h.PairRecordsSibling(slug), h.Anchor)
	prime := h.Location.AnchorPath()

	run := func(cwd string, args ...string) (string, int) {
		var out bytes.Buffer
		code := clihelp.ExecuteIn(Command(), cwd, &out, append([]string{"landed"}, args...))
		return out.String(), code
	}
	tagCommit := func(message string) string {
		gitkit.Git(t, pairRecords, "add", "-A", "_lym")
		gitkit.Git(t, pairRecords, "commit", "-m", message)
		tip := gitkit.Git(t, pairRecords, "rev-parse", "HEAD")
		name := fabriclayout.ArchiveTagName(slug, tip)
		gitkit.Git(t, pairRecords, "tag", name, tip)
		return name
	}

	reviewRound := filepath.Join(filepath.FromSlash(loomengine.LoomReviewsDirRel()), "code", "round-1", "reviewer", "round-1-review.md")
	decisionRecord := filepath.FromSlash(loomengine.DiscussionDecisionRecordRel())
	keptAsks := filepath.Join("_lym", "kept", "asks", "asks.json")
	keptRow := filepath.Join("_lym", "kept", "index-row.json")
	keptLink := filepath.Join("_lym", "kept", "link")
	filekit.Write(t, filepath.Join(pairRecords, decisionRecord), "# Decision record\n")
	filekit.Write(t, filepath.Join(pairRecords, reviewRound), "review\n")
	filekit.Write(t, filepath.Join(pairRecords, keptAsks), "{}\n")
	filekit.Write(t, filepath.Join(pairRecords, keptRow), `{"slug":"pair","landing_commit":"abc123","landing_time":"2026-01-05T00:00:00Z","kept_records":[]}`)
	if err := os.Symlink("index-row.json", filepath.Join(pairRecords, keptLink)); err != nil {
		t.Fatalf("Symlink: %v", err)
	}
	indexedTag := tagCommit("records: the run with an index row")
	gitkit.Git(t, pairRecords, "rm", "-q", "--", filepath.ToSlash(keptRow))
	plainTag := tagCommit("records: the run without an index row")

	out, code := run(prime)
	listing := envelope.RequireOK(t, out)
	var listed []string
	for _, item := range listing.Raw["runs"].([]any) {
		line := item.(map[string]any)
		if line["slug"] == slug {
			listed = append(listed, line["tag"].(string))
		}
	}
	if code != 0 || !reflect.DeepEqual(listed, []string{indexedTag, plainTag}) {
		t.Fatalf("listing: exit %d, tags %v; want exit 0 and %v", code, listed, []string{indexedTag, plainTag})
	}

	out, code = run(prime, "--since", "2999-01-01")
	if later, _ := envelope.RequireOK(t, out).Raw["runs"].([]any); code != 0 || len(later) != 0 {
		t.Errorf("--since after every tag: exit %d, runs %v; want exit 0 and none", code, later)
	}

	out, code = run(prime, "--slug", slug)
	bySlug := envelope.RequireOK(t, out)
	lines := bySlug.Raw["runs"].([]any)
	if first, _ := lines[0].(map[string]any); code != 0 || len(lines) != 2 || first["tag"] != indexedTag || first["row"] == nil {
		t.Fatalf("--slug: exit %d, runs %v; want %s first with its full index row, then %s", code, lines, indexedTag, plainTag)
	}

	root := t.TempDir()
	extracted := filepath.Join(root, "first")
	out, code = run(prime, "--slug", slug, "--extract", extracted)
	result := envelope.RequireOK(t, out)
	if code != 0 {
		t.Fatalf("--extract into a new dir: exit %d, output %s", code, out)
	}
	for _, rel := range []string{decisionRecord, reviewRound, keptAsks, keptRow} {
		if _, err := os.Stat(filepath.Join(extracted, rel)); err != nil {
			t.Errorf("extract lacks %s: %v", rel, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(extracted, keptLink)); !os.IsNotExist(err) {
		t.Errorf("the symlink was created in the extract: %v", err)
	}
	if skipped := fmt.Sprint(result.Raw["skipped"]); !strings.Contains(skipped, filepath.ToSlash(keptLink)) {
		t.Errorf("skipped = %s; want it to name %s", skipped, filepath.ToSlash(keptLink))
	}

	plainDir := filepath.Join(root, "plain")
	if out, code = run(prime, "--slug", slug, "--tag", plainTag, "--extract", plainDir); code != 0 {
		t.Fatalf("--tag extract: exit %d, output %s", code, out)
	}
	if got := describePath(t, filepath.Join(plainDir, "_lym", "kept")); got != "dir asks" {
		t.Errorf("the run without an index row: kept directory = %q; want only asks", got)
	}
	if _, err := os.Stat(filepath.Join(plainDir, decisionRecord)); err != nil {
		t.Errorf("the run without an index row lacks its decision record: %v", err)
	}

	emptyDir := filepath.Join(root, "empty")
	if err := os.Mkdir(emptyDir, 0o755); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	if out, code = run(prime, "--slug", slug, "--extract", emptyDir); code != 0 {
		t.Fatalf("--extract into an empty dir: exit %d, output %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(emptyDir, decisionRecord)); err != nil {
		t.Errorf("the empty directory did not receive the run: %v", err)
	}

	refusals := []struct {
		name    string
		dir     func(root string) string
		prepare func(t *testing.T, dir string)
		args    func(dir string) []string
		want    string
		// wantSibling says the message names the row's own extract sibling path instead of want.
		wantSibling bool
	}{
		{
			name:    "a non-empty dir",
			prepare: func(t *testing.T, dir string) { filekit.Write(t, filepath.Join(dir, "keep.txt"), "x") },
			args:    func(dir string) []string { return []string{"--slug", slug, "--extract", dir} },
			want:    "empty or new directory",
		},
		{
			name: "a symlink dir",
			prepare: func(t *testing.T, dir string) {
				target := dir + "-target"
				if err := os.Mkdir(target, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, dir); err != nil {
					t.Fatal(err)
				}
			},
			args: func(dir string) []string { return []string{"--slug", slug, "--extract", dir} },
			want: "real directory",
		},
		{
			name:    "a file dir",
			prepare: func(t *testing.T, dir string) { filekit.Write(t, dir, "x") },
			args:    func(dir string) []string { return []string{"--slug", slug, "--extract", dir} },
			want:    "real directory",
		},
		{
			name: "a slug with no archive tag",
			args: func(dir string) []string { return []string{"--slug", "nothing", "--extract", dir} },
			want: "lym report landed",
		},
		{
			name: "a tag of another slug",
			args: func(dir string) []string {
				return []string{"--slug", slug, "--tag", fabriclayout.ArchiveTagPrefix + "other/abc123", "--extract", dir}
			},
			want: "lym report landed --slug " + slug,
		},
		{
			name:    "a leftover sibling",
			prepare: func(t *testing.T, dir string) { filekit.Write(t, filepath.Join(dir+".extract", "left.txt"), "x") },
			args:    func(dir string) []string { return []string{"--slug", slug, "--extract", dir} },
			want:    "remove it by its path",
		},
		{
			name: "a leftover symlink sibling",
			prepare: func(t *testing.T, dir string) {
				if err := os.Symlink(root, dir+".extract"); err != nil {
					t.Fatal(err)
				}
			},
			args:        func(dir string) []string { return []string{"--slug", slug, "--extract", dir} },
			wantSibling: true,
		},
		{
			name: "the current directory",
			dir:  func(string) string { return prime },
			args: func(dir string) []string { return []string{"--slug", slug, "--extract", dir} },
			want: "outside the current directory",
		},
		{
			name: "a directory holding the current directory",
			dir:  func(string) string { return filepath.Dir(prime) },
			args: func(dir string) []string { return []string{"--slug", slug, "--extract", dir} },
			want: "outside the current directory",
		},
		{
			name: "extract without a slug",
			args: func(dir string) []string { return []string{"--extract", dir} },
			want: "--slug",
		},
	}
	for i, tt := range refusals {
		dir := filepath.Join(root, fmt.Sprintf("refused-%d", i))
		if tt.dir != nil {
			dir = tt.dir(root)
		}
		if tt.prepare != nil {
			tt.prepare(t, dir)
		}
		before := []string{describePath(t, dir), describePath(t, dir+".extract")}

		out, code := run(prime, tt.args(dir)...)

		if code != 1 {
			t.Errorf("%s: exit %d, output %s; want a refusal with exit 1", tt.name, code, out)
		}
		want := tt.want
		if tt.wantSibling {
			want = dir + ".extract"
		}
		envelope.RequireErr(t, out, want)
		if after := []string{describePath(t, dir), describePath(t, dir+".extract")}; !reflect.DeepEqual(before, after) {
			t.Errorf("%s: state changed from %v to %v; want no write", tt.name, before, after)
		}
	}
}
