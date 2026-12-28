# Measured: eleven hand-written atomic writes

```yaml
date: 2026-12-28
commit: 75aa874db
by: cuts-one-atomic-write, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

| Cut | Before, after | Tests | Test processes | Git calls | Gate CPU s | Gate wall s | Binary KB | Command CPU | Command memory | Command processes | Load | Effect or other reason |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| cut:cuts-one-atomic-write | 75aa874db, edd428b03 | 40,495 → 40,496 | 56,040 → 56,060 | 53,830 → 53,844 | 787.1 → 781.6 | 60.0 → 59.2 | 103,993 → 103,970 | none over the limit; `config gate --resolved` 0.039 → 0.042 s | none over the limit; `quarry toc` 83.2 → 80.0 MB | none | 2.4 to 10.5 | The one test more is the new form's own. No other figure passed its limit. The reason is one place for a rule that eleven files copy, three of them with a weaker form. |

## Tests that are gone

None.
One is new: `TestAtomicWriteInExistingDir_KeepsTheModeAndLeavesAMissingDirectoryAlone`.

## Spread

- **Gate before:** call `1798439283375315655-1112632`.
- **Gate after:** call `1798439804816054554-1219595`.
  An earlier one, `1798439641612990655-1186260` on `a23233d41`, is void, since two tests failed in it.
  Both made a write fail through the name of its temporary file, which the cut changed.
  `edd428b03` makes the same writes fail with a read-only directory, and changes no code outside tests.
- **Binary after:** built at `a23233d41`, whose code outside tests is that of `edd428b03`.
- **Commands:** 15 rounds of both builds in turn, and one traced run of each.
  Every exit code was 0.
  Each cell is the median, with the lowest and highest in parentheses.

| Command | CPU s before | CPU s after | Peak MB before | Peak MB after |
|---|---|---|---|---|
| `version` | 0.028 (0.025–0.050) | 0.029 (0.023–0.038) | 45.0 (44.1–45.6) | 44.2 (43.3–45.8) |
| `--help` | 0.026 (0.023–0.033) | 0.028 (0.022–0.036) | 44.0 (43.1–44.3) | 43.3 (42.8–45.2) |
| `board list` | 0.550 (0.513–0.752) | 0.527 (0.505–0.745) | 52.1 (51.3–53.3) | 51.8 (51.0–53.1) |
| `config gate --resolved` | 0.039 (0.036–0.052) | 0.042 (0.036–0.057) | 46.8 (45.6–47.4) | 46.2 (45.2–47.0) |
| `quarry toc internal/gatecli` | 0.764 (0.733–0.910) | 0.791 (0.749–0.890) | 83.2 (75.6–86.1) | 80.0 (76.4–86.9) |
| `loom peers` | 0.676 (0.637–1.079) | 0.681 (0.644–1.228) | 105.0 (104.3–112.7) | 104.8 (103.7–111.2) |
| `loom lint-limits` | 0.839 (0.774–1.256) | 0.859 (0.759–1.282) | 252.1 (216.1–314.0) | 255.1 (210.9–311.0) |
| `fabric status` | 0.470 (0.439–0.649) | 0.459 (0.394–0.812) | 180.9 (144.6–181.9) | 180.6 (143.8–181.4) |
