// Package commentlint checks the `//` comment lines a diff touches against two line rules:
// a line breaks only at a sentence end, a colon, a semicolon or a comma, never at a fixed-column wrap,
// and a line's text stays under LineLengthLimit characters.
// Each finding names the rule it breaks, and a wrapped break's text names the line ends that pass.
//
// Lint and LintCommitRange are told the worktree, the base and the extensions of the source files to read.
// They resolve no cwd.
// They scan a source file's text as Go source, so the extensions must be those of Go source alone.
// Lint diffs the working tree against the base, HEAD when the base is empty, untracked source files included,
// so an uncommitted fix is checked as it stands.
// LintCommitRange diffs the base against HEAD and reads no working tree, so it checks the committed tree.
// Both detect renames, so a pure rename adds no line.
// A diff with no source file yields no findings, and so does an empty extension list.
//
// A break between two consecutive prose lines of a paragraph is checked only when it is new:
// the words on its two sides are not adjacent across a line end in the base text.
// A line end an edit carries over unchanged is not new,
// so fixing one flagged break never makes another break of the block checked,
// and a legacy wrapped block is flagged only where an edit creates a break.
// A word rename inside a legacy wrapped paragraph therefore flags none of its breaks,
// but a rename that changes a line's word count still makes the breaks around that line new.
//
// A checked break passes when its line ends in `.`, `!`, `?`, `:`, `;` or `,`.
// A closing `)`, quote or backtick may follow that mark.
//
// A directive comment (`//go:`, `//lym:`, `//testtiming:`, `//nolint`) ends the block it sits in.
// The prose above it is still checked.
// A paragraph is the lines of a block between blank comment lines.
// It is skipped whole when any of its lines is indented code, a doc-comment list item or a heading.
// A generated file is skipped whole.
// The line classifiers, the break rule and the length rule are exported,
// so a tool that rewrites comments lays its lines out by the rules this package checks.
//
// Bound: the break rule reads only how a line ends.
// A fixed-column wrap that falls on a comma passes.
// So does a break at a comma in a sentence short enough for one line.
// A comment's line breaks are never a review finding.
//
// The line-length rule checks a line of a comment block only when it is new or changed:
// a line whose text stands unchanged in a comment block of the base text is skipped.
// It counts the characters, not bytes, of the text after `//` without the line's indentation or a list item's marker.
// A line whose counted text is LineLengthLimit characters or more is a finding.
// A heading, a blockquote (`>`) or a table row (`|`) is exempt.
// A line holding a URL, code span or other unbroken word that alone reaches the limit is exempt too.
// Directive comments, end-of-line comments and generated files are not checked.
//
// Bound: where an over-long line is split is not checked here;
// the wrapped-break check only judges the break a split leaves.
package commentlint
