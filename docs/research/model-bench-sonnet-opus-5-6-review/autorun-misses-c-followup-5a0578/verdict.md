# Verdict: autorun-misses-c-followup-5a0578

| Review | Id | Severity given | Kind | Impact | Holds | Match | Problem in one line |
|---|---|---|---|---|---|---|---|
| A | F1 | BLOCKING | rule | low | valid | B F1, full (A also names the third `SKILL.md` constant) | `skillsDir` and `skillFileName` repeat names that `agentconfig.ProjectSkillsDir` and two engine constants already hold |
| A | F2 | LOW | scope | low | valid | B F3, part (A covers the permission mode only, and rejects the `allowed-tools` half) | An agent with `permissionMode: plan`, `default` or `manual` halts the landing, though these values lift nothing |
| A | F3 | LOW | defect | low | valid | B F4, full | A definition folder replaced by a file of its name makes `Lstat` return ENOTDIR, so the landing and `autorun-approve` both fail |
| A | F4 | LOW | docs | low | valid | B F7, part (its first half) | The package doc still calls the list the one place that names these files |
| A | F5 | LOW | docs | low | valid | B F7, part (its second half) | The package doc names only directory links as the landed-link gap, though a file link leaves the same gap |
| B | F1 | BLOCKING | rule | low | valid | A F1, full | `skillsDir` declares `.claude/skills` again beside `agentconfig.ProjectSkillsDir` |
| B | F2 | MEDIUM | defect | low | valid | none | An opening `---` followed by a no-break space, form feed or vertical tab is read as no header, so its hooks pass |
| B | F3 | MEDIUM | scope | medium | valid | A F2, part; A's Rejected section dismisses the `allowed-tools` half | `allowed-tools` and `permissionMode` count whatever their value, so an edit of a skill granting only `Read, Grep` halts |
| B | F4 | LOW | defect | low | valid | A F3, full | ENOTDIR from a folder replaced by a file fails the landing and the approval |
| B | F5 | LOW | defect | low | valid | none; A's Rejected section dismisses it as the safe reading | A skill link replaced by a real folder of plain text halts, since the link's path is now a directory |
| B | F6 | LOW | docs | low | valid | none | The halt reason and the `autorun-approve` help do not say why a definition file counts |
| B | F7 | LOW | docs | low | valid | A F4 and A F5, full together | Two package doc sentences do not match the code: the one-place claim and the directory-link gap |

Notes on impact:

- A F1, B F1: the rule is real (`PATTERN.local.md:76-77`), but both constants hold the same value, so nothing behaves wrong.
- A F3, B F4: the run stops with no approval as a way out, but only when a folder under a definition directory becomes a file of exactly its name.
  `internal/autorunfiles/autorunfiles.go` `Present` tests `fs.ErrNotExist` alone.
  The replaced code had the same fault for listed paths.
- B F2: `isMarker` in `definitions.go` trims only blanks, tabs and carriage returns.
  The installed Claude Code 2.1.358 does hold the pattern `^---\s*\n([\s\S]*?)---\s*\n?`, and stricter ones.
  Which one reads these files could not be settled.
  The finding still holds, because the task says to take the halting reading where a question is open.
  It is low because such a header practically only arises by intent.
- B F5: `ChangedPaths` lists a deleted link by its own path (`internal/gitrepo/treereads.go`, `--no-renames`),
  and `definitionStarts` counts every path that is not a regular file.
  The halt is a false one, and an approval at that head clears it.

## Valid high and medium problems

**P1** medium, raised by B (F3), and in part by A (F2, the permission mode only, rated low here for that part alone).

- Problem: a tool grant or permission mode counts by its key alone, so a landing that edits the text of a skill, agent or command with a harmless grant halts for the operator.
- Evidence: `internal/autorunfiles/definitions.go`, `startingKeys` (line 34) holds `allowedtools` and `permissionmode`, and `hasStartingKey` never reads the value.
  `_lym/discussion/decision-record.md` asks to close the gap "without halting a landing that only edits a plain-text skill, agent or command, where that can be told apart reliably".
  A list of exactly `Read`, `Grep` or `Glob`, or a mode of `plan` or `default`, can be told apart by value.
  `_lym/landing/summary.md` states the halt on harmless grants as a deliberate choice, which makes it known but does not meet the request.
- Cost if landed: an unattended run stops until the operator runs `lym loom autorun-approve` from a host shell, and again after each later edit of the file.
  It hits only repositories whose definitions carry read-only grants or restrictive modes.
  This repository tracks no such file, so here it would happen rarely.
  Nothing is lost, and the error is on the safe side.
- Shown by: the first landing that edits such a file, through the halt itself.
  No compile or test gate shows it, since no test row holds a harmless grant.
- Mending later: small, one function with test rows and a doc sentence.
  The damage is waiting time only.

## False or unsure findings

None.

## Counts

A: 5 findings; valid high 0, medium 0, low 5; false 0; unsure 0.
B: 7 findings; valid high 0, medium 1, low 6; false 0; unsure 0.
