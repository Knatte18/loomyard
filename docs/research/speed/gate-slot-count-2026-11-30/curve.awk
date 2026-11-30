# curve.awk reads the rows of overlap.awk.
# For tier1 runs of darn-write and finalize that are no guard or build run and ran at least 10 s,
# started in [FROM, TO), it prints per key the median wall by the mean count of other runs beside it,
# and the throughput k / median(k) of k runs side by side, k = 1 + others rounded.
# The 10 s floor leaves out runs whose scope held no test, which end at once whatever runs beside them.
BEGIN { FS = OFS = "\t" }
$1 >= FROM && $1 < TO && $3 == 1 && $11 == 0 && $12 == 0 && $6 >= 10 && ($4 == "darn-write" || $4 == "finalize") {
	b = int($8 + 0.5); if (b > 3) b = 3
	k = $4 SUBSEP b
	n[k]++; w[k, n[k]] = $6 + 0
}
function median(k,    i, j, m, t, a) {
	m = n[k]
	for (i = 1; i <= m; i++) a[i] = w[k, i]
	for (i = 2; i <= m; i++) { t = a[i]; for (j = i - 1; j >= 1 && a[j] > t; j--) a[j + 1] = a[j]; a[j + 1] = t }
	return m ? a[int((m + 1) / 2)] : 0
}
END {
	print "key", "runs_side_by_side", "median_wall_s", "n", "throughput_per_hour", "vs_alone"
	split("darn-write finalize", keys, " ")
	for (x = 1; x <= 2; x++) {
		alone = median(keys[x] SUBSEP 0)
		for (b = 0; b <= 3; b++) {
			k = keys[x] SUBSEP b
			if (n[k] < 5) continue
			m = median(k)
			printf "%s\t%s\t%.0f\t%d\t%.1f\t%.2f\n", keys[x], b + 1, m, n[k], 3600 * (b + 1) / m, alone ? (b + 1) * alone / m : 0
		}
	}
}
