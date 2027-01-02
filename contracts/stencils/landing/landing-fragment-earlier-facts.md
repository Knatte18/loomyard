<!-- This is the rule on the two sources of what a run found out and its diff cannot show:
     the change description a run archived before it wrote a new one, and the board notes the run filed.
     The Describe writer and its reviewer include it by name, as an item of their list of sources.
     Only the writing session is given writer_commit.
     With it set, the writer keeps the earlier description's text, so the rule against copying it is left out.
     It declares no engine block. -->

- The earlier description this one replaces, when the run has one: of the files `summary-<UTC time>.md` beside `{{.description_path}}`, the one with the latest time.
  The notes the run filed on the board: `lym board list-full | jq '.tasks[] | select(.filed_by == "{{.slug}}")'`, which prints nothing when it filed none.
{{- if .writer_commit}}
  The new description keeps the earlier one's text where it still holds.
  Both also give facts the diff cannot show, such as what was found, its cause and how often it occurred.
  A figure in the earlier description that a later commit may have changed, a size or a test result included,
  is taken again from the current tree or the run record, or left out.
{{- else}}
  Both are sources only of facts the diff cannot show, such as what was found, its cause and how often it occurred.
  Check each such fact against the current diff before you rely on it, and never copy the text itself.
  Apart from such a count of how often something occurred,
  every figure, a size or a test result included, comes from the current tree and the run record.
{{- end}}
