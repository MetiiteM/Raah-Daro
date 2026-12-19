package linktest

const minMTU = 1200
const maxMTU = 1500

func searchMTU(ok func(int) bool) int {
	if !ok(minMTU) {
		return 0
	}
	lo, hi := minMTU, maxMTU
	for lo < hi {
		m := (lo + hi + 1) / 2
		if ok(m) {
			lo = m
		} else {
			hi = m - 1
		}
	}
	return lo
}
func recommendedMSS(n int) int {
	if n < minMTU || n > maxMTU {
		return 0
	}
	return n - 40
}
