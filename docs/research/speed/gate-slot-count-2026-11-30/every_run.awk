# every_run.awk reads the rows of overlap.awk.
# Per slot period, for every run that carries a wait, it prints the runs, the mean wait
# and the share of runs that waited over 30 s.
BEGIN { FS = OFS = "\t" }
function label(t) {
	if (t < 1795760814) return "3 slots, to 11-27 06:26 UTC"
	if (t < 1795874893) return "4 slots, to 11-28 14:08 UTC"
	if (t < 1795947607) return "2 slots, 11-28 14:08 to 11-29 10:20 UTC"
	return "3 slots, from 11-29 10:20 UTC"
}
$7 >= 0 {
	p = label($1)
	n[p]++; ws[p] += $7
	if ($7 > 30) over[p]++
}
END {
	print "period", "runs", "mean_wait_s", "waited_over_30_s_percent"
	for (p in n) printf "%s\t%d\t%.0f\t%.0f\n", p, n[p], ws[p] / n[p], 100 * over[p] / n[p]
}
