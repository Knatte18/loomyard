# latency.awk reads the rows of overlap.awk.
# Per slot period, for tier1 runs of darn-write and finalize that are no guard or build run, ran at least 10 s
# and carry a wait, it prints the runs, the mean wait, the median wall, the median of wait and wall together,
# and the mean count of other runs beside them.
BEGIN { FS = OFS = "\t" }
function label(t) {
	if (t < 1795392000) return ""
	if (t < 1795760814) return "3 slots, 11-23 00:00 to 11-27 06:26 UTC"
	if (t < 1795874893) return "4 slots, to 11-28 14:08 UTC"
	if (t < 1795947607) return "2 slots, 11-28 14:08 to 11-29 10:20 UTC"
	return "3 slots, from 11-29 10:20 UTC"
}
$3 == 1 && $11 == 0 && $12 == 0 && $6 >= 10 && ($4 == "darn-write" || $4 == "finalize") && $7 >= 0 {
	p = label($1); if (p == "") next
	n[p]++; ws[p] += $7; os[p] += $8
	wall[p, n[p]] = $6 + 0; tot[p, n[p]] = $6 + $7
	labels[p] = 1
}
function median(arr, p, m,    i, j, t, a) {
	for (i = 1; i <= m; i++) a[i] = arr[p, i]
	for (i = 2; i <= m; i++) { t = a[i]; for (j = i - 1; j >= 1 && a[j] > t; j--) a[j + 1] = a[j]; a[j + 1] = t }
	return a[int((m + 1) / 2)]
}
END {
	print "period", "runs", "mean_wait_s", "median_wall_s", "median_wait_plus_wall_s", "mean_others"
	for (p in labels) printf "%s\t%d\t%.0f\t%.0f\t%.0f\t%.2f\n", p, n[p], ws[p] / n[p], median(wall, p, n[p]), median(tot, p, n[p]), os[p] / n[p]
}
