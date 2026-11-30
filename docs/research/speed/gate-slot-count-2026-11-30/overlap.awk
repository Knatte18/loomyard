# overlap.awk reads the rows of extract.jq twice, as pass=1 runs.tsv pass=2 runs.tsv, and writes one row per run
# that held a slot: hold_start end tier key slots wall wait others period scope guard build.
# others is the time-weighted mean count of other runs holding a slot beside it, from 5-second bins.
# wait is the slot hold less the wait start, -1 for a record that lacks either.
# period is the hub's slot count when the run took its slot; 5 marks the 3-slot period from 11-29 10:20 UTC.
BEGIN { FS = OFS = "\t"; BIN = 5 }
function period(t) {
	# Commit times of the hub's gate.yaml, UTC epoch seconds.
	if (t < 1795760814) return 3
	if (t < 1795762364) return 4
	if (t < 1795762631) return 2
	if (t < 1795874893) return 4
	if (t < 1795947607) return 2
	return 5
}
pass == 1 {
	if ($9 == 1 || $14 == 1 || $8 <= 0 || $4 == "") next
	hs = ($2 != "" ? $2 : $3); e = $4
	for (b = int(hs / BIN); b <= int(e / BIN); b++) count[b]++
	next
}
pass == 2 {
	if ($9 == 1 || $14 == 1 || $8 <= 0 || $4 == "") next
	hs = ($2 != "" ? $2 : $3); e = $4
	n = 0; s = 0
	for (b = int(hs / BIN); b <= int(e / BIN); b++) { s += count[b] - 1; n++ }
	wait = ($2 != "" && $1 != "") ? $2 - $1 : -1
	print hs, e, $5, $6, $7, $8, wait, (n ? s / n : 0), period(hs), $15, $12, $13
}
