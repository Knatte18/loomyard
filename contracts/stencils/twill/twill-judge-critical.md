<!-- This is the twill critical-judge part: the host-neutral steps that have the writer judge each lens finding as a critical fixer.
     The writer also records each disposition.
     internal/twilldirective renders it into the twill directive for a host that asks for the critical fixer.
     The spawning module hands that renderer every host value, so this block names no file, step, verb or section of any one host.
     It declares these required markers:
     {{.governing_input}}, {{.dispute_evidence}} and {{.disposition_place}}.
     It includes fan-fragment-dispositions for the three dispositions. -->

The dispositions of step 4:

{{template "fan-fragment-dispositions"}}
A dispute's evidence is {{.dispute_evidence}}.
Keeping a waiver, a deferral or an unplanned test against a finding is a dispute and needs the same evidence.

4. Judge every finding: merge duplicates across lenses, then give each one disposition by the rules above, weighing its premise against the code and {{.governing_input}}.
5. Record the lens review at `{{.disposition_place}}`: one line per finding, with its lens, its severity and its disposition: `disputed` with its ground and the evidence, `fixed differently` with the proposed change you did not make, why, and what changed instead, or `fixed as proposed` with what changed.
   Name a fork that returned no report.
