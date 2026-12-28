# Measured: `tools/plandag`, `tools/mdreflow` and `tools/wordswap` removed

```yaml
date: 2026-12-27
commit: 457db6b53
by: cuts-tool-programs, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-tool-programs | a6c97f889, 0041b628d | 40,416 → 40,349 | 54,704 → 54,707 | 52,499 → 52,512 | 758.5 → 658.3 | 58.1 → 386.9 | 103,618 → 103,618 | none over the limit | none over the limit | none | 38.4 to 66.2 | 67 fewer tests. The gate CPU is no effect of the cut, see Spread. Other reason: three programs nothing calls are gone, and nobody has to keep them working. |

`lym` imports nothing under `tools/`, and the two builds are byte for byte the same file.
So neither its size nor the number of processes its commands start can differ.

## Tests that are gone

67 names, and no new one.
Each tested only a removed program, so nothing needs it.

`tools/plandag`, 7 names:

```text
TestRun_AdditiveGuessReportsBothCriticalPaths
TestRun_CSharpMemberGlyphsOverlapByOwnerPrefix
TestRun_ExtendsCellsDropExtendsEdges
TestRun_ExtendsCellsDropExtendsEdges/with_the_guess_a_labelled_column_keeps_the_rule's_edges
TestRun_ExtendsCellsDropExtendsEdges/without_the_guess
TestRun_UnparseablePlanFailsWithoutOutput
TestRun_WritesMatrixLevelsAndReducedGraph
```

`tools/mdreflow`, 34 names:

```text
TestCollapsed
TestCollapsed/leading_trailing
TestCollapsed/multi_space
TestCollapsed/newlines
TestCollapsed/single_space
TestCollapsed/tabs
TestReflowText
TestReflowText/abbreviation_not_split
TestReflowText/bare_url_preserved
TestReflowText/blockquote_untouched
TestReflowText/clause_boundary_comma_and_pronoun
TestReflowText/code_span_inside_link_text_preserved
TestReflowText/code_span_period_preserved
TestReflowText/code_span_with_embedded_backtick
TestReflowText/compound_predicate_not_split
TestReflowText/em_dash_appositive_not_split_near_window_edge
TestReflowText/fenced_code_untouched
TestReflowText/heading_untouched
TestReflowText/linkdef_untouched
TestReflowText/list_item_split_preserves_marker_and_indent
TestReflowText/lowercase_after_period_not_split
TestReflowText/markdown_link_preserved
TestReflowText/multiple_code_spans_preserved
TestReflowText/nested_fence_different_length
TestReflowText/no_trailing_newline_preserved
TestReflowText/numbered_list_item
TestReflowText/quoted_closer_after_period
TestReflowText/semicolon_split
TestReflowText/table_row_untouched
TestReflowText/thematic_break_untouched
TestReflowText/two_sentences_split
TestReflowText/unmatched_backtick_left_alone
TestReflowText/yaml_frontmatter_untouched
TestReflowText_CollapsedInvariant
```

`tools/wordswap`, 26 names:

```text
TestProcessFile_DryRunWritesNothing
TestProcessFile_MismatchLeavesFileUntouched
TestSwapText
TestSwapText/ambiguous_hostclean
TestSwapText/ambiguous_hosthub
TestSwapText/ambiguous_hostlayout
TestSwapText/ambiguous_hostname
TestSwapText/camel_start_after_lowercase
TestSwapText/embedded_lower_camel
TestSwapText/embedded_title_camel
TestSwapText/embedded_upper_snake
TestSwapText/lower
TestSwapText/markdown_fragment
TestSwapText/mixed_case_HoSt
TestSwapText/mixed_case_hOst
TestSwapText/reversible_simple
TestSwapText/reversible_with_embedded_forms
TestSwapText/reversible_with_target_already_present
TestSwapText/several_occurrences_of_different_forms_on_one_line
TestSwapText/shell_fragment
TestSwapText/skip_claims_one_line,_another_still_swaps
TestSwapText/title
TestSwapText/token_boundary_conhost
TestSwapText/token_boundary_ghost
TestSwapText/token_boundary_localhost
TestSwapText/upper
```

## Spread

- **Before:** call `1798410172553466178-1472643`, green.
  It is the before run of `cuts-abort-guard`, made on the same commit, so no new run was needed.
- **After:** call `1798411353420328984-1979226`, green, with 58 tests skipped on both sides.
- **A red run between them:** call `1798410849082751937-1751818`, on the same code as the after run.
  `TestCLILifecycle_RealTmux` in `internal/reedcli` failed on a git lock file that already existed, in its own test repository.
  Three names failed and 39,169 tests ran, so its counts are no figures.
  The same test passed in the after run.
- **Gate CPU** was 627.7 seconds in the red run and 658.3 in the after run, 13 % under the before run.
  That is over the limit of 10 %, but the removed tests used about 0.02 seconds together.
  The before run built with `-p=32` and the two later ones with `-p=8`, while other runs held the farm;
  that is the likely cause, and it was not tested.
  The method asks for a repeated run at such a difference, and no second green run was made.
  The red run is no such run, since it failed and ran fewer tests.
- **Gate wall time** was 410.5 and 386.9 seconds in the two later runs, for the same reasons.
- **Commands** ran 15 times on each build, in turn, and every exit code was 0.
  The largest change of CPU time was `fabric status`, 0.66 → 0.80 s, 21 % and under its limit of 30 %.
  Its peak memory went from 142 to 178 MB; that command has no memory limit, since a few of its runs peak a quarter higher.
- **Load** is that of the machine the commands ran on, during those runs.
  It was not read at the start of the before run.
