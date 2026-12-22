// docslink_test.go guards markdown link and anchor integrity under docs/: every inline markdown link's file part and #anchor must resolve somewhere in the repo.
// The verbatim data under a study's data/ directory in docs/research/ is outside the guard.
// Its placement in internal/lymcwd is a file-layout convenience, not an ownership claim on markdown links by that package.

package lymcwd

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// inlineLinkPattern matches an inline markdown link "[text](target)". Reference-style links
// ("[text][ref]") and angle-bracket autolinks ("<https://...>") do not match this pattern and are
// therefore out of grammar, per the Link grammar decision recorded in _mill/discussion.md.
var inlineLinkPattern = regexp.MustCompile(`\[([^\]]*)\]\(([^)\s]+)\)`)

// atxHeadingPattern matches an ATX heading line ("#" through "######" followed by a space) after
// leading whitespace has been trimmed.
var atxHeadingPattern = regexp.MustCompile(`^#{1,6} `)

// docsLinkSlug implements GitHub's heading-slug rule: strip a leading run of "#" characters and the
// single following space, delete every backtick, lowercase the remainder, delete every rune that is
// not a Unicode letter, a Unicode digit, "_", "-", or a space, then replace each remaining space
// with "-". The deletion step is a deletion, not a replacement — an em-dash surrounded by spaces
// leaves the two spaces behind, which become a double hyphen once spaces are replaced.
func docsLinkSlug(heading string) string {
	s := heading

	i := 0
	for i < len(s) && s[i] == '#' {
		i++
	}
	s = s[i:]
	s = strings.TrimPrefix(s, " ")

	s = strings.ReplaceAll(s, "`", "")
	s = strings.ToLower(s)

	var kept strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == ' ' {
			kept.WriteRune(r)
		}
	}

	return strings.ReplaceAll(kept.String(), " ", "-")
}

// docsLink is one inline markdown link found in a document, carrying its 1-based source line and
// its raw, unresolved target string.
type docsLink struct {
	Line   int
	Target string
}

// docsLinkExtract returns every inline markdown link in data, in document order, with its 1-based
// line number. It tracks fenced code blocks (both ``` and ~~~ fences, opened and closed at line
// start allowing up to three leading spaces) and skips every link-shaped match found inside a
// fence, since a fenced example of a broken link is documentation, not a broken link.
func docsLinkExtract(data []byte) []docsLink {
	var links []docsLink

	inFence := false
	var fenceChar byte

	for i, line := range strings.Split(string(data), "\n") {
		if marker, isFence := fenceMarker(line); isFence {
			if !inFence {
				inFence = true
				fenceChar = marker
			} else if marker == fenceChar {
				inFence = false
			}
			continue
		}
		if inFence {
			continue
		}

		for _, match := range inlineLinkPattern.FindAllStringSubmatch(line, -1) {
			links = append(links, docsLink{Line: i + 1, Target: match[2]})
		}
	}

	return links
}

// fenceMarker reports whether line opens or closes a fenced code block (allowing up to three
// leading spaces before the fence), returning the fence character ('`' or '~') when it does.
func fenceMarker(line string) (byte, bool) {
	trimmed := strings.TrimLeft(line, " ")
	if len(line)-len(trimmed) > 3 {
		return 0, false
	}
	if strings.HasPrefix(trimmed, "```") {
		return '`', true
	}
	if strings.HasPrefix(trimmed, "~~~") {
		return '~', true
	}
	return 0, false
}

// docsLinkHeadingAnchors returns the set of anchors for every ATX heading in data, in document
// order, skipping headings inside fenced code blocks. Each heading's text is passed through
// docsLinkSlug, and GitHub's duplicate-disambiguation suffixes are applied: the first occurrence of
// a slug is bare, the second gets "-1", the third "-2", and so on.
func docsLinkHeadingAnchors(data []byte) map[string]bool {
	anchors := make(map[string]bool)
	seen := make(map[string]int)

	inFence := false
	var fenceChar byte

	for _, line := range strings.Split(string(data), "\n") {
		if marker, isFence := fenceMarker(line); isFence {
			if !inFence {
				inFence = true
				fenceChar = marker
			} else if marker == fenceChar {
				inFence = false
			}
			continue
		}
		if inFence {
			continue
		}

		trimmed := strings.TrimLeft(line, " ")
		if len(line)-len(trimmed) > 3 || !atxHeadingPattern.MatchString(trimmed) {
			continue
		}

		base := docsLinkSlug(trimmed)
		occurrence := seen[base]
		seen[base] = occurrence + 1
		if occurrence == 0 {
			anchors[base] = true
			continue
		}
		anchors[base+"-"+strconv.Itoa(occurrence)] = true
	}

	return anchors
}

// TestDocsLinkSlug covers GitHub's heading-slug rules against literal data, including the three worked examples from _mill/discussion.md's "Link-checker implementation notes" and a fourth case for the Fabric Git Invariant heading, since card 5 links depend on exactly that slug.
//
//testtiming:keep pins GitHub's heading-slug rules on literal headings, which the links scan covering its blocks only meets through the repo's own docs
func TestDocsLinkSlug(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		heading string
		want    string
	}{
		{
			name:    "phase machine em-dash heading",
			heading: "## The phase machine — a flat producer list, no predefined slots",
			want:    "the-phase-machine--a-flat-producer-list-no-predefined-slots",
		},
		{
			name:    "summary artifact backtick and slash heading",
			heading: "## The summary artifact — `_lym/webster/summary.md`",
			want:    "the-summary-artifact--_lymwebstersummarymd",
		},
		{
			name:    "when it runs colon heading",
			heading: "## When it runs: deferred to merge-time, not mid-task",
			want:    "when-it-runs-deferred-to-merge-time-not-mid-task",
		},
		{
			name:    "fabric git invariant parens and plus heading",
			heading: "## Fabric Git Invariant (code + records)",
			want:    "fabric-git-invariant-code--records",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := docsLinkSlug(tt.heading)
			if got != tt.want {
				t.Errorf("docsLinkSlug(%q) = %q; want %q", tt.heading, got, tt.want)
			}
		})
	}
}

// TestDocsLinkExtract covers the inline-link grammar over literal data: plain links, links whose text carries backticks, multiple links on one line, fence skipping for both fence styles, and that reference-style links plus autolinks are silently ignored as out of grammar.
//
//testtiming:keep pins the inline-link grammar and fence skipping on literal data, which the links scan covering its blocks only meets through the repo's own docs
func TestDocsLinkExtract(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		data string
		want []docsLink
	}{
		{
			name: "plain inline link",
			data: "See [loom.md](loom.md) for details.",
			want: []docsLink{{Line: 1, Target: "loom.md"}},
		},
		{
			name: "link text with backticks",
			data: "See [`internal/fabricengine`](../../internal/fabricengine/doc.go).",
			want: []docsLink{{Line: 1, Target: "../../internal/fabricengine/doc.go"}},
		},
		{
			name: "two links on one line",
			data: "[a](a.md) and [b](b.md)",
			want: []docsLink{{Line: 1, Target: "a.md"}, {Line: 1, Target: "b.md"}},
		},
		{
			name: "link inside backtick fence is skipped",
			data: "text\n```\n[a](a.md)\n```\nmore",
			want: nil,
		},
		{
			name: "link inside tilde fence is skipped",
			data: "text\n~~~\n[a](a.md)\n~~~\nmore",
			want: nil,
		},
		{
			name: "reference-style link and autolink are ignored",
			data: "[text][ref] and <https://example.com>\n\n[ref]: target.md",
			want: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := docsLinkExtract([]byte(tt.data))
			if len(got) != len(tt.want) {
				t.Fatalf("docsLinkExtract(%q) = %v; want %v", tt.data, got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("docsLinkExtract(%q)[%d] = %v; want %v", tt.data, i, got[i], tt.want[i])
				}
			}
		})
	}
}

// TestDocsLinkHeadingAnchors covers anchor-set construction over literal data: distinct headings, duplicate-slug disambiguation up to three occurrences, and that a "#"-prefixed line inside a fence never counts as a heading.
//
//testtiming:keep pins anchor-set construction and duplicate-slug disambiguation on literal data, which the links scan covering its blocks only meets through the repo's own docs
func TestDocsLinkHeadingAnchors(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		data string
		want map[string]bool
	}{
		{
			name: "distinct headings",
			data: "# One\n## Two\n### Three\n",
			want: map[string]bool{"one": true, "two": true, "three": true},
		},
		{
			name: "two identically-slugging headings",
			data: "## Foo\n## Foo\n",
			want: map[string]bool{"foo": true, "foo-1": true},
		},
		{
			name: "three identically-slugging headings",
			data: "## Foo\n## Foo\n## Foo\n",
			want: map[string]bool{"foo": true, "foo-1": true, "foo-2": true},
		},
		{
			name: "hash-prefixed line inside fence is not a heading",
			data: "```\n# Not A Heading\n```\n## Real Heading\n",
			want: map[string]bool{"real-heading": true},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := docsLinkHeadingAnchors([]byte(tt.data))
			if len(got) != len(tt.want) {
				t.Fatalf("docsLinkHeadingAnchors(%q) = %v; want %v", tt.data, got, tt.want)
			}
			for k := range tt.want {
				if !got[k] {
					t.Errorf("docsLinkHeadingAnchors(%q) missing anchor %q; got %v", tt.data, k, got)
				}
			}
		})
	}
}

// docsLinkIsResearchData reports whether relPath, slash-separated and relative to the repository root, lies under a data/ directory of a study in docs/research/.
// A study sits in a topic folder, perhaps inside a series folder, so the data/ directory may lie at any depth below the topic folder's own level; a data/ folder directly under a topic belongs to no study and is scanned.
// Such files are prompts and reviewer output captured verbatim, whose links are never rewritten to resolve from where the file sits.
func docsLinkIsResearchData(relPath string) bool {
	parts := strings.Split(relPath, "/")
	return len(parts) > 5 && parts[0] == "docs" && parts[1] == "research" && slices.Contains(parts[4:len(parts)-1], "data")
}

// docsLinkKey is the allowlist key of one (file, target) link instance: the base-relative, slash-normalized path of the file the link was found in and the raw target string exactly as written in the source, joined by a space (a target never contains whitespace).
func docsLinkKey(file, target string) string {
	return file + " " + target
}

// docsLinkBreak is one unresolved markdown link found by a scan.
type docsLinkBreak struct {
	File   string
	Line   int
	Target string
	Reason string // "missing file" or "missing anchor"
}

// docsLinkResolve resolves one split link target against the repo tree rooted at repoRoot, where
// relPath and data identify the containing file the link was found in. It returns "missing file" or
// "missing anchor" when the target does not resolve, or "" when it does. A same-file fragment
// (filePart == "") resolves against data's own headings; otherwise filePart is resolved relative to
// the containing file's directory, its existence on disk is checked, and — only when it exists,
// ends in ".md", and fragment is non-empty — fragment is resolved against that target file's own
// headings. A target that exists but does not end in ".md" has its existence checked and no anchor
// check attempted.
func docsLinkResolve(repoRoot, relPath string, data []byte, filePart, fragment string, hasFragment bool) string {
	if filePart == "" {
		if hasFragment && fragment != "" && !docsLinkHeadingAnchors(data)[fragment] {
			return "missing anchor"
		}
		return ""
	}

	targetAbs := filepath.Clean(filepath.Join(repoRoot, filepath.Dir(filepath.FromSlash(relPath)), filepath.FromSlash(filePart)))
	info, err := os.Stat(targetAbs)
	if err != nil {
		return "missing file"
	}
	// A target that resolves to a directory (e.g. a trailing-slash link to a directory listing)
	// exists but is never a .md file, so no anchor check applies to it either.
	if info.IsDir() || !strings.HasSuffix(targetAbs, ".md") || !hasFragment || fragment == "" {
		return ""
	}

	targetData, readErr := os.ReadFile(targetAbs)
	if readErr != nil {
		return "missing file"
	}
	if !docsLinkHeadingAnchors(targetData)[fragment] {
		return "missing anchor"
	}
	return ""
}

// docsLinkScan walks every ".md" file under roots (base-relative, "." for the whole tree) via scankit, extracts every inline link, and resolves each one against the tree rooted at base.
// A file under a data/ directory of a study in docs/research/ is visited but its links are never extracted.
// The root restriction is source-side only: roots names which files are scanned for outgoing links
// and never restricts where a target may point — every target is resolved wherever it lands in the
// tree, including the #anchor of any ".md" target whether or not that target is itself inside roots.
// breaks is every unresolved link whose docsLinkKey is not in allow;
// stale is every allow key that no break in this run — allowlisted or not — matched, which is how a stale allowlist entry (its link now resolves, or its keyed file was renamed or deleted away) is reported.
// scanned is the number of markdown files visited.
func docsLinkScan(t *testing.T, base string, roots []string, allow []scankit.Entry) (breaks []docsLinkBreak, stale []string, scanned int) {
	t.Helper()

	allowlist := scankit.NewAllowlist(allow)

	scanned = scankit.Walk(t, scankit.Options{Base: base, Roots: roots, Exts: []string{".md"}, Filter: scankit.All}, func(f *scankit.File) {
		relPath, data := f.Rel, f.Data
		if docsLinkIsResearchData(relPath) {
			return
		}
		for _, link := range docsLinkExtract(data) {
			target := link.Target
			if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") || strings.HasPrefix(target, "mailto:") {
				continue
			}

			filePart, fragment, hasFragment := strings.Cut(target, "#")
			reason := docsLinkResolve(base, relPath, data, filePart, fragment, hasFragment)
			if reason == "" {
				continue
			}

			if allowlist.Allowed(docsLinkKey(relPath, target)) {
				continue
			}
			breaks = append(breaks, docsLinkBreak{File: relPath, Line: link.Line, Target: target, Reason: reason})
		}
	})

	return breaks, allowlist.Stale(), scanned
}

// docsLinkAllowlist holds the broken links the scan admits, such as a kept record's link to a deleted page.
// Each entry states its reason and is keyed by file and target, never by line number.
// An entry that matches no break is reported as deletable.
var docsLinkAllowlist = []scankit.Entry{
	{
		Key: docsLinkKey("docs/benchmarks/cold-restore-bytes.md", "../tenter-network.md"),
		Why: "the benchmark record keeps its text as measured, and the page it links to stays readable at the tag before-tenting-removal",
	},
}

// TestEnforcement_MarkdownLinks is the permanent guard behind the Markdown Link Integrity invariant:
// every inline markdown link in a .md file under docs/ must resolve, both its file part
// and its #anchor.
// Files under a data/ directory of a study in docs/research/ are not scanned for outgoing links:
// they hold verbatim captures whose links are never rewritten.
//
//lym:guard
func TestEnforcement_MarkdownLinks(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("repo", func(t *testing.T) {
		breaks, stale, scanned := docsLinkScan(t, scankit.Root(t), []string{"docs"}, docsLinkAllowlist)

		scankit.RequireFloor(t, scanned, 1, "markdown link scan")
		for _, b := range breaks {
			t.Errorf("broken markdown link: %s:%d  %s  %s", b.File, b.Line, b.Reason, b.Target)
		}
		for _, u := range stale {
			t.Errorf("stale allowlist entry, delete it: %s", u)
		}
	})

	// writeTree materializes files (each keyed by a slash-separated path relative to the tree
	// root) under a fresh t.TempDir() and returns the tree's absolute root. None of these paths
	// may contain "testdata" -- scankit skips any directory whose name contains that
	// substring, which would make the built fixture walk to zero files and pass vacuously.
	writeTree := func(t *testing.T, files map[string]string) string {
		t.Helper()
		root := t.TempDir()
		for relPath, content := range files {
			full := filepath.Join(root, filepath.FromSlash(relPath))
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatalf("mkdir for %s: %v", relPath, err)
			}
			if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
				t.Fatalf("write %s: %v", relPath, err)
			}
		}
		return root
	}

	t.Run("relative link to existing file with no fragment resolves", func(t *testing.T) {
		root := writeTree(t, map[string]string{
			"a.md": "[b](b.md)\n",
			"b.md": "# B\n",
		})
		breaks, stale, _ := docsLinkScan(t, root, []string{"."}, nil)
		if len(breaks) != 0 || len(stale) != 0 {
			t.Errorf("docsLinkScan() breaks=%v stale=%v; want none", breaks, stale)
		}
	})

	t.Run("relative link to missing file produces missing file break", func(t *testing.T) {
		root := writeTree(t, map[string]string{
			"a.md": "[b](b.md)\n",
		})
		breaks, _, _ := docsLinkScan(t, root, []string{"."}, nil)
		if len(breaks) != 1 || breaks[0].Reason != "missing file" {
			t.Errorf("docsLinkScan() breaks=%v; want one missing file break", breaks)
		}
	})

	t.Run("fragment matching a heading in the target file resolves", func(t *testing.T) {
		root := writeTree(t, map[string]string{
			"a.md": "[b](b.md#some-heading)\n",
			"b.md": "## Some Heading\n",
		})
		breaks, _, _ := docsLinkScan(t, root, []string{"."}, nil)
		if len(breaks) != 0 {
			t.Errorf("docsLinkScan() breaks=%v; want none", breaks)
		}
	})

	t.Run("fragment with no matching heading produces missing anchor break", func(t *testing.T) {
		root := writeTree(t, map[string]string{
			"a.md": "[b](b.md#no-such-heading)\n",
			"b.md": "## Some Heading\n",
		})
		breaks, _, _ := docsLinkScan(t, root, []string{"."}, nil)
		if len(breaks) != 1 || breaks[0].Reason != "missing anchor" {
			t.Errorf("docsLinkScan() breaks=%v; want one missing anchor break", breaks)
		}
	})

	t.Run("same-file fragment resolves against the containing file's own headings", func(t *testing.T) {
		root := writeTree(t, map[string]string{
			"a.md": "## Some Heading\n\n[self](#some-heading)\n",
		})
		breaks, _, _ := docsLinkScan(t, root, []string{"."}, nil)
		if len(breaks) != 0 {
			t.Errorf("docsLinkScan() breaks=%v; want none", breaks)
		}
	})

	t.Run("http https and mailto targets are skipped and never produce a break", func(t *testing.T) {
		root := writeTree(t, map[string]string{
			"a.md": "[h](http://example.com/x) [s](https://example.com/y) [m](mailto:a@example.com)\n",
		})
		breaks, _, _ := docsLinkScan(t, root, []string{"."}, nil)
		if len(breaks) != 0 {
			t.Errorf("docsLinkScan() breaks=%v; want none", breaks)
		}
	})

	t.Run("allowlisted pair produces no break and leaves unmatched empty", func(t *testing.T) {
		root := writeTree(t, map[string]string{
			"a.md": "[b](b.md)\n",
		})
		allow := []scankit.Entry{{Key: docsLinkKey("a.md", "b.md"), Why: "test"}}
		breaks, stale, _ := docsLinkScan(t, root, []string{"."}, allow)
		if len(breaks) != 0 {
			t.Errorf("docsLinkScan() breaks=%v; want none (allowlisted)", breaks)
		}
		if len(stale) != 0 {
			t.Errorf("docsLinkScan() stale=%v; want none", stale)
		}
	})

	t.Run("stale allowlist entry whose link now resolves is reported in unmatched", func(t *testing.T) {
		root := writeTree(t, map[string]string{
			"a.md": "[b](b.md)\n",
			"b.md": "# B\n",
		})
		allow := []scankit.Entry{{Key: docsLinkKey("a.md", "b.md"), Why: "test"}}
		breaks, stale, _ := docsLinkScan(t, root, []string{"."}, allow)
		if len(breaks) != 0 {
			t.Errorf("docsLinkScan() breaks=%v; want none", breaks)
		}
		if len(stale) != 1 || stale[0] != docsLinkKey("a.md", "b.md") {
			t.Errorf("docsLinkScan() stale=%v; want the now-resolved entry reported stale", stale)
		}
	})

	t.Run("stale allowlist entry whose keyed file no longer exists is reported in unmatched", func(t *testing.T) {
		// The renamed-away case: the allowlisted file is not present in this tree at all, so the
		// walk never visits it and never produces a matching break. A naive "does the link now
		// resolve" staleness check would never catch this; docsLinkScan's "was this key matched
		// by any break in this run" definition catches it because it was never matched.
		root := writeTree(t, map[string]string{
			"other.md": "# Other\n",
		})
		allow := []scankit.Entry{{Key: docsLinkKey("renamed-away.md", "b.md"), Why: "test"}}
		breaks, stale, _ := docsLinkScan(t, root, []string{"."}, allow)
		if len(breaks) != 0 {
			t.Errorf("docsLinkScan() breaks=%v; want none", breaks)
		}
		if len(stale) != 1 || stale[0] != docsLinkKey("renamed-away.md", "b.md") {
			t.Errorf("docsLinkScan() stale=%v; want the renamed-away entry reported stale", stale)
		}
	})

	t.Run("research study data at any depth is skipped while the report itself is scanned", func(t *testing.T) {
		root := writeTree(t, map[string]string{
			"docs/research/topic/x/data/prompts/step.md":  "[p](pattern/PATTERN-x.md)\n",
			"docs/research/topic/series/x/data/output.md": "[p](pattern/PATTERN-x.md)\n",
			"docs/research/topic/x/report.md":             "[p](pattern/PATTERN-x.md)\n",
			"docs/research/data/x.md":                     "[p](pattern/PATTERN-x.md)\n",
			"docs/research/topic/data/x.md":               "[p](pattern/PATTERN-x.md)\n",
			"docs/other/data/x.md":                        "[p](pattern/PATTERN-x.md)\n",
		})
		breaks, _, _ := docsLinkScan(t, root, []string{"docs"}, nil)
		var want []docsLinkBreak
		for _, file := range []string{"docs/other/data/x.md", "docs/research/data/x.md", "docs/research/topic/data/x.md", "docs/research/topic/x/report.md"} {
			want = append(want, docsLinkBreak{File: file, Line: 1, Target: "pattern/PATTERN-x.md", Reason: "missing file"})
		}
		if !slices.Equal(breaks, want) {
			t.Errorf("docsLinkScan() breaks=%v; want %v", breaks, want)
		}
	})

	t.Run("link-shaped text inside fences is ignored end-to-end", func(t *testing.T) {
		root := writeTree(t, map[string]string{
			"a.md": "text\n```\n[missing](no-such-file.md)\n```\nmore\n~~~\n[missing2](also-no-such-file.md)\n~~~\n",
		})
		breaks, _, _ := docsLinkScan(t, root, []string{"."}, nil)
		if len(breaks) != 0 {
			t.Errorf("docsLinkScan() breaks=%v; want none (fenced links ignored)", breaks)
		}
	})

	t.Run("two identically-slugging headings both resolve via foo and foo-1", func(t *testing.T) {
		root := writeTree(t, map[string]string{
			"a.md": "[first](b.md#foo) [second](b.md#foo-1)\n",
			"b.md": "## Foo\n## Foo\n",
		})
		breaks, _, _ := docsLinkScan(t, root, []string{"."}, nil)
		if len(breaks) != 0 {
			t.Errorf("docsLinkScan() breaks=%v; want none", breaks)
		}
	})

	t.Run("non-md target existence is checked with no anchor check attempted", func(t *testing.T) {
		root := writeTree(t, map[string]string{
			"a.md":   "[doc](doc.go#nonexistent-anchor)\n",
			"doc.go": "package p\n",
		})
		breaks, _, _ := docsLinkScan(t, root, []string{"."}, nil)
		if len(breaks) != 0 {
			t.Errorf("docsLinkScan() breaks=%v; want none -- non-.md target with fragment skips anchor check", breaks)
		}
	})

	t.Run("missing non-md target still produces a missing file break", func(t *testing.T) {
		root := writeTree(t, map[string]string{
			"a.md": "[gone](gone.go)\n",
		})
		breaks, _, _ := docsLinkScan(t, root, []string{"."}, nil)
		if len(breaks) != 1 || breaks[0].Reason != "missing file" {
			t.Errorf("docsLinkScan() breaks=%v; want one missing file break", breaks)
		}
	})
}
