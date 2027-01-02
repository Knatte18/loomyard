# Verdict: architecture-glossary

| Review | Id | Severity given | Kind | Impact | Holds | Match | Problem in one line |
|---|---|---|---|---|---|---|---|
| A | F1 | LOW | docs | low | valid | B F1, full | `overview.md:49` and `:3135` say the package map lists the shared packages, but `internal/clihelp`, `internal/fslink`, `internal/stencilstore` and `internal/configreg` have no line in it. |
| A | F2 | LOW | docs | low | valid | none | The map line for `internal/proc` (`overview.md:466`) says process reads and signals work on Linux and Windows, but `internal/proc/doc.go` says most of them work on Linux only. |
| B | F1 | LOW | docs | low | valid | A F1, full | `overview.md:49` and `:3135` say the package map lists the shared packages, but `internal/fslink`, `internal/beneath`, `internal/configreg` and others have no line in it. |
| B | F2 | NIT | docs | low | valid | none | The tapestry row (`glossary.md:35`) says "every step", though rows of other recipes are not in it; the same sentence goes on to name motif and arras, so little is lost. |
| B | F3 | NIT | docs | low | valid | none | The map line for `internal/loggerconfig` (`overview.md:463`) says how many trace files are kept, but `trace_retention_count` in `template.yaml` counts trace groups. |

Both reviews also considered the wider gap in the package map.
A rejected it as a finding of its own, since the entry does not order the map completed, and kept the false claim as F1.
B merged a second report of the same claim into its F1.
Neither review mentions the other's unmatched findings: A says seven of the eight added map lines agree with their packages, which misses B F3.

## Valid high and medium problems

None.

## False or unsure findings

None.

## Counts

A: 2 findings; valid high 0, medium 0, low 2; false 0; unsure 0.
B: 3 findings; valid high 0, medium 0, low 3; false 0; unsure 0.
