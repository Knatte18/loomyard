// mechanical.go builds the verbs that edit files by a fixed rule, with no agent: `reflow` and `swap`.

package rewritecli

import (
	"context"
	"fmt"
	"io"
	"regexp"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/rewriteengine"
)

// reflowCommand returns the verb that puts Markdown on one sentence per line.
func reflowCommand() *cobra.Command {
	var dryRun bool
	cmd := &cobra.Command{
		Use:         "reflow <path>...",
		Short:       "put the prose of Markdown files on one sentence per line",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `reflow puts each sentence of the paragraphs and list items of Markdown files on
a line of its own. It also breaks after a semicolon, and after a comma before
and, but or or when the word opens a clause with its own subject, and joins
lines broken anywhere else. Headings, tables, block quotes, code blocks, HTML
blocks, front matter and hard line breaks stay as written.

It changes line breaks only. A file whose words or structure would change is
left untouched and named in refused, and the call then fails.

Each path is a file or a glob, from the current directory. ** matches no deeper
than *, so let git list a whole tree. No other verb runs reflow: a repository
may lay out its Markdown another way.

Example:
  lym rewrite reflow --dry-run README.md 'docs/*.md'
  lym rewrite reflow $(git ls-files '*.md')`,
		Args: cobra.MinimumNArgs(1),
		RunE: clihelp.WrapRunCtx(func(ctx context.Context, out io.Writer, args []string) int {
			return editFiles(ctx, out, args, dryRun, rewriteengine.Reflow)
		}),
	}
	addDryRun(cmd, &dryRun)
	return cmd
}

// swapCommand returns the verb that replaces one word by another.
func swapCommand() *cobra.Command {
	var dryRun bool
	var skip []string
	cmd := &cobra.Command{
		Use:         "swap <from> <to> <path>...",
		Short:       "replace one word by another in files of any language and keep its case",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `swap replaces the word <from> by the word <to> in identifiers, comments, strings
and prose. host, Host and HOST each keep their case, also as a part of an
identifier, such as hostPath, myHost and HOST_PATH. <to> takes the case of
each place, so capitals inside it are lost. A part of a longer word, such as
host in ghost, is no match.

A place that may be another word, such as hostname, HOSTS or hOst, is left as
written and named in doubtful, and the call then fails, with the other places
swapped. So is an uppercase <from> of one letter, which may as well be
capitalised. Edit such a place by hand, or pass --skip with a regular
expression that matches its line: each place on such a line is left as written
and named in skipped.

A file that is not UTF-8, or whose swap cannot be undone byte for byte, is left
untouched and named in refused, and the call then fails.

Each path is a file or a glob, from the current directory. ** matches no deeper
than *, so let git list a whole tree. No other verb runs swap.

Example:
  lym rewrite swap host pair --dry-run --skip 'hostname' 'internal/*/*.go'
  lym rewrite swap host pair $(git ls-files)`,
		Args: cobra.MinimumNArgs(3),
		RunE: clihelp.WrapRunCtx(func(ctx context.Context, out io.Writer, args []string) int {
			var skips []*regexp.Regexp
			for _, pattern := range skip {
				compiled, err := regexp.Compile(pattern)
				if err != nil {
					return output.Err(out, fmt.Sprintf("rewrite: --skip: %v", err))
				}
				skips = append(skips, compiled)
			}
			swap, err := rewriteengine.NewSwap(args[0], args[1], skips)
			if err != nil {
				return output.Err(out, "rewrite: "+err.Error())
			}
			return editFiles(ctx, out, args[2:], dryRun, swap)
		}),
	}
	addDryRun(cmd, &dryRun)
	cmd.Flags().StringArrayVar(&skip, "skip", nil, "regular expression for lines to leave as written; repeatable")
	return cmd
}

// addDryRun gives cmd the flag that keeps it from writing.
func addDryRun(cmd *cobra.Command, dryRun *bool) {
	cmd.Flags().BoolVar(dryRun, "dry-run", false, "say what would change and write nothing")
}

// editFiles runs edit over the files that patterns name from ctx's directory and prints the result.
// The call fails when a file was refused or a place is doubtful.
func editFiles(ctx context.Context, out io.Writer, patterns []string, dryRun bool, edit func(string) rewriteengine.TextEdit) int {
	cwd, err := lymcwd.CwdFrom(ctx)
	if err != nil {
		return output.Err(out, "rewrite: "+err.Error())
	}
	edits, err := rewriteengine.EditFiles(cwd, patterns, dryRun, edit)
	if err != nil {
		return output.Err(out, "rewrite: "+err.Error())
	}
	fields := map[string]any{"dry_run": dryRun, "changed": append([]string{}, edits.Changed...), "unchanged": edits.Unchanged}
	if len(edits.Refused) > 0 {
		fields["refused"] = edits.Refused
	}
	if len(edits.Doubtful) > 0 {
		fields["doubtful"] = edits.Doubtful
	}
	if len(edits.Skipped) > 0 {
		fields["skipped"] = edits.Skipped
	}
	if len(edits.Refused)+len(edits.Doubtful) > 0 {
		return output.ErrFields(out, fmt.Sprintf("rewrite: files left untouched: %d, named in refused; doubtful places left as written: %d, named in doubtful",
			len(edits.Refused), len(edits.Doubtful)), fields)
	}
	return output.Ok(out, fields)
}
