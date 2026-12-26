<!-- This is the rule on the two sources of what a run found out and its diff cannot show:
     the change description a run archived before it wrote a new one, and the board notes the run filed.
     The Describe writer and its reviewer include it by name, as an item of their list of sources.
     It declares no engine block. -->

- The earlier description this one replaces, when the run has one: of the files `summary-<UTC time>.md` beside `{{.description_path}}`, the one with the latest time.
  The notes the run filed on the board: `lym board list-full | jq '.tasks[] | select(.filed_by == "{{.slug}}")'`, which prints nothing when it filed none.
  Both are sources only of facts the diff cannot show, such as what was found, its cause and how often it occurred.
  Check each such fact against the current diff before you rely on it, and never copy the text itself.
  Apart from such a count of how often something occurred,
  every figure, a size or a test result included, comes from the current tree and the run records.
