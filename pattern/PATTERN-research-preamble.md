# PATTERN-research-preamble

A study's report shows at a glance when it ran, on what, by whom, and what became of it,
so a reader never takes a long-fixed problem for an open one.

## Rule

- Every report `docs/research/README.md` lists opens with a fenced `yaml` block right under its title:
  `date`, `commit`, `by`, `status` and `outcome`, and no other field.
  The index defines each field.
- `date` is `YYYY-MM-DD` and `commit` a hex commit, each `unknown` where the sources do not give it.
- `status` is one of `open`, `acted-on`, `declined` and `superseded`.
  `outcome` is never `unknown`.
  A `declined` outcome says why; a `superseded` outcome links the report of the study that replaced it.
- The index entry's outcome opens with the status for an `open`, `declined` or `superseded` study,
  and with none of those words for an `acted-on` one.
- A new study starts at `status: open`.
- A change that acts on a study, declines it or replaces it
  updates the report's preamble and its index entry in the same change,
  and leaves the rest of the report as it was.

## Enforcement

`cmd/lym/researchpreamble_test.go` reads the index and every report it lists.
It fails for a report with no preamble right under its title, a missing, extra or malformed field,
an `outcome` of `unknown`, or a status outside the four;
for a `declined` outcome with no reason and a `superseded` one with no link to another existing file;
for a list item that opens with a link but is not in the `- [name](path)` shape;
and for an index entry with no outcome line or one whose outcome disagrees with its report's status.

- Bound: a report the index does not list is not checked, so a study committed without its index entry passes.
- Bound: the check cannot tell whether a status is still true;
  that a change acting on a study updates it is review discipline.
- Bound: a stated commit is checked for shape, not for being on `main`.
