# PATTERN-research-preamble

A reader must see what became of a study, so that no long-fixed problem passes for an open one.
The section "The report preamble" of `docs/research/README.md` defines the fields.

- Every report that index lists opens with a fenced `yaml` block right under its title:
  `date`, `commit`, `by`, `status` and `outcome`, and no other field.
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

`cmd/lym/researchpreamble_test.go` checks the index and every report it lists against these rules,
and fails a list item that opens with a link but is not in the `- [name](path)` shape.

- Bound: a report the index does not list is not checked, so a study committed without its index entry passes.
- Bound: the check cannot tell whether a status is still true;
  that a change acting on a study updates it is review discipline.
- Bound: a stated commit is checked for shape, not for being on `main`.
