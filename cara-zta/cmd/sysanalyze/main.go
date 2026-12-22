// Command sysanalyze performs run-level paired statistical analysis over
// extended system-level benchmark CSV outputs (plan §11.2).
package main

import (
	"bytes"
	"encoding/csv"
	"flag"
	"fmt"
	"math"
	"math/rand"
	"os"
	"sort"
	"strconv"
	"strings"
)

type StatSummary struct {
	N          int
	MeanA      float64 // baseline (e.g. B3_full or plain)
	SDA        float64
	MedA       float64
	IQRA       float64
	MeanB      float64 // comparison (e.g. P1_cara or hardened)
	SDB        float64
	MedB       float64
	IQRB       float64
	RatioMed   float64
	RatioCILo  float64
	RatioCIHi  float64
	WilcoxonP  float64
	RankBisR   float64
	TStat      float64
	PairedTP   float64
	HedgesGz   float64
	NonZeroN   int
}

func meanSD(xs []float64) (float64, float64) {
	n := float64(len(xs))
	if n == 0 {
		return math.NaN(), math.NaN()
	}
	var sum float64
	for _, x := range xs {
		sum += x
	}
	m := sum / n
	if len(xs) < 2 {
		return m, 0
	}
	var ss float64
	for _, x := range xs {
		d := x - m
		ss += d * d
	}
	return m, math.Sqrt(ss / (n - 1))
}

func quantileSorted(s []float64, q float64) float64 {
	n := len(s)
	if n == 0 {
		return math.NaN()
	}
	if n == 1 {
		return s[0]
	}
	pos := q * float64(n-1)
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	frac := pos - float64(lo)
	return s[lo]*(1-frac) + s[hi]*frac
}

func medianIQR(xs []float64) (float64, float64) {
	if len(xs) == 0 {
		return math.NaN(), math.NaN()
	}
	s := append([]float64(nil), xs...)
	sort.Float64s(s)
	med := quantileSorted(s, 0.5)
	iqr := quantileSorted(s, 0.75) - quantileSorted(s, 0.25)
	return med, iqr
}

func bootMedianCI(xs []float64, seed int64) (float64, float64, float64) {
	med, _ := medianIQR(xs)
	if len(xs) < 2 {
		return med, med, med
	}
	rng := rand.New(rand.NewSource(seed))
	const B = 2000
	meds := make([]float64, B)
	buf := make([]float64, len(xs))
	for b := 0; b < B; b++ {
		for i := range buf {
			buf[i] = xs[rng.Intn(len(xs))]
		}
		meds[b], _ = medianIQR(buf)
	}
	sort.Float64s(meds)
	return med, meds[int(0.025*B)], meds[int(0.975*B)-1]
}

// exactWilcoxon computes the exact two-sided Wilcoxon signed-rank p-value
// (dropping exact zero differences, assigning average ranks for ties) and the
// rank-biserial correlation r = (W+ - W-) / S_total.
func exactWilcoxon(diffs []float64) (pVal float64, rankBiserial float64, nonZero int) {
	type item struct {
		abs  float64
		sign int
	}
	var items []item
	for _, d := range diffs {
		if d > 0 {
			items = append(items, item{abs: d, sign: 1})
		} else if d < 0 {
			items = append(items, item{abs: -d, sign: -1})
		}
	}
	nonZero = len(items)
	if nonZero == 0 {
		return 1.0, 0.0, 0
	}
	sort.Slice(items, func(i, j int) bool { return items[i].abs < items[j].abs })

	ranks := make([]float64, nonZero)
	var totalRankSum, wPlus, wMinus float64
	for i := 0; i < nonZero; {
		j := i + 1
		for j < nonZero && math.Abs(items[j].abs-items[i].abs) <= 1e-12 {
			j++
		}
		avgRank := float64(i+1+j) / 2.0
		for k := i; k < j; k++ {
			ranks[k] = avgRank
			totalRankSum += avgRank
			if items[k].sign > 0 {
				wPlus += avgRank
			} else {
				wMinus += avgRank
			}
		}
		i = j
	}
	rankBiserial = (wPlus - wMinus) / totalRankSum
	wObs := math.Min(wPlus, wMinus)

	if nonZero <= 20 {
		total := 1 << uint(nonZero)
		extreme := 0
		for mask := 0; mask < total; mask++ {
			var wp, wm float64
			for bit := 0; bit < nonZero; bit++ {
				if (mask & (1 << uint(bit))) != 0 {
					wp += ranks[bit]
				} else {
					wm += ranks[bit]
				}
			}
			if math.Min(wp, wm) <= wObs+1e-9 {
				extreme++
			}
		}
		pVal = float64(extreme) / float64(total)
		return pVal, rankBiserial, nonZero
	}

	// Normal approximation for larger n (>20).
	mu := totalRankSum / 2.0
	var sqSum float64
	for _, r := range ranks {
		sqSum += r * r
	}
	sd := math.Sqrt(sqSum / 4.0)
	if sd == 0 {
		return 1.0, rankBiserial, nonZero
	}
	z := (math.Abs(wPlus-mu) - 0.5) / sd
	if z < 0 {
		z = 0
	}
	pVal = math.Erfc(z / math.Sqrt2)
	return pVal, rankBiserial, nonZero
}

// betacf evaluates continued fraction for incomplete beta function I_x(a, b) (Numerical Recipes).
func betacf(a, b, x float64) float64 {
	const maxit = 200
	const eps = 3e-14
	const fpmin = 1e-300
	qab := a + b
	qap := a + 1.0
	qam := a - 1.0
	c := 1.0
	d := 1.0 - qab*x/qap
	if math.Abs(d) < fpmin {
		d = fpmin
	}
	d = 1.0 / d
	h := d
	for m := 1; m <= maxit; m++ {
		m2 := float64(2 * m)
		aa := float64(m) * (b - float64(m)) * x / ((qam + m2) * (a + m2))
		d = 1.0 + aa*d
		if math.Abs(d) < fpmin {
			d = fpmin
		}
		c = 1.0 + aa/c
		if math.Abs(c) < fpmin {
			c = fpmin
		}
		d = 1.0 / d
		h *= d * c
		aa = -(a + float64(m)) * (qab + float64(m)) * x / ((a + m2) * (qap + m2))
		d = 1.0 + aa*d
		if math.Abs(d) < fpmin {
			d = fpmin
		}
		c = 1.0 + aa/c
		if math.Abs(c) < fpmin {
			c = fpmin
		}
		d = 1.0 / d
		del := d * c
		h *= del
		if math.Abs(del-1.0) < eps {
			break
		}
	}
	return h
}

func betai(a, b, x float64) float64 {
	if x <= 0 {
		return 0
	}
	if x >= 1 {
		return 1
	}
	la, _ := math.Lgamma(a)
	lb, _ := math.Lgamma(b)
	lab, _ := math.Lgamma(a + b)
	bt := math.Exp(lab - la - lb + a*math.Log(x) + b*math.Log(1.0-x))
	if x < (a+1.0)/(a+b+2.0) {
		return bt * betacf(a, b, x) / a
	}
	return 1.0 - bt*betacf(b, a, 1.0-x)/b
}

// pairedTTest computes paired t-statistic, two-sided p-value, and Hedges' g_z.
func pairedTTest(diffs []float64) (tStat, pVal, hedgesGz float64) {
	n := len(diffs)
	if n < 2 {
		return math.NaN(), math.NaN(), math.NaN()
	}
	m, sd := meanSD(diffs)
	if sd == 0 {
		if m == 0 {
			return 0, 1.0, 0
		}
		if m > 0 {
			return math.Inf(1), 0, math.Inf(1)
		}
		return math.Inf(-1), 0, math.Inf(-1)
	}
	df := float64(n - 1)
	se := sd / math.Sqrt(float64(n))
	tStat = m / se
	x := df / (df + tStat*tStat)
	pVal = betai(df/2.0, 0.5, x)
	dz := m / sd
	jCorr := 1.0 - 3.0/(4.0*df-1.0)
	hedgesGz = dz * jCorr
	return tStat, pVal, hedgesGz
}

func SummarizePairs(a, b []float64) StatSummary {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	s := StatSummary{N: n}
	if n == 0 {
		return s
	}
	s.MeanA, s.SDA = meanSD(a[:n])
	s.MedA, s.IQRA = medianIQR(a[:n])
	s.MeanB, s.SDB = meanSD(b[:n])
	s.MedB, s.IQRB = medianIQR(b[:n])

	diffs := make([]float64, n)
	var ratios []float64
	for i := 0; i < n; i++ {
		diffs[i] = b[i] - a[i]
		if a[i] != 0 {
			ratios = append(ratios, b[i]/a[i])
		}
	}
	if len(ratios) > 0 {
		s.RatioMed, s.RatioCILo, s.RatioCIHi = bootMedianCI(ratios, 42)
	} else {
		s.RatioMed, s.RatioCILo, s.RatioCIHi = math.NaN(), math.NaN(), math.NaN()
	}
	s.WilcoxonP, s.RankBisR, s.NonZeroN = exactWilcoxon(diffs)
	s.TStat, s.PairedTP, s.HedgesGz = pairedTTest(diffs)
	return s
}

func fmtFloat(v float64, prec int) string {
	if math.IsNaN(v) {
		return "n/a"
	}
	if math.IsInf(v, 1) {
		return "+inf"
	}
	if math.IsInf(v, -1) {
		return "-inf"
	}
	return strconv.FormatFloat(v, 'f', prec, 64)
}

func main() {
	inPath := flag.String("in", "", "input CSV path")
	outPath := flag.String("out", "", "output Markdown path")
	groupCol := flag.String("group", "stage", "grouping column name (e.g., stage, batch_attrs, config)")
	baseEngine := flag.String("base", "B3_full", "baseline engine/variant value")
	compEngine := flag.String("comp", "P1_cara", "comparison engine/variant value")
	engCol := flag.String("eng-col", "engine", "engine/variant column name")
	repCol := flag.String("rep-col", "rep", "repetition index column name")
	title := flag.String("title", "Statistical Analysis", "markdown section title")
	flag.Parse()

	if *inPath == "" {
		fmt.Fprintln(os.Stderr, "-in is required")
		os.Exit(2)
	}
	raw, err := os.ReadFile(*inPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "open csv: %v\n", err)
		os.Exit(1)
	}
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	rows, err := csv.NewReader(bytes.NewReader(raw)).ReadAll()
	if err != nil || len(rows) < 2 {
		fmt.Fprintf(os.Stderr, "read csv: %v (rows=%d)\n", err, len(rows))
		os.Exit(1)
	}

	colIdx := map[string]int{}
	for i, c := range rows[0] {
		colIdx[strings.TrimSpace(c)] = i
	}
	gIdx, okG := colIdx[*groupCol]
	eIdx, okE := colIdx[*engCol]
	rIdx, okR := colIdx[*repCol]
	if !okG || !okE || !okR {
		fmt.Fprintf(os.Stderr, "missing required columns (%s=%v, %s=%v, %s=%v)\n",
			*groupCol, okG, *engCol, okE, *repCol, okR)
		os.Exit(1)
	}

	type metricSpec struct {
		col   string
		label string
		prec  int
	}
	candidateMetrics := []metricSpec{
		{"achieved_iter_rps", "Achieved it/s", 2},
		{"dropped_iterations", "Dropped iters", 1},
		{"http_p50_ms", "HTTP p50 (ms)", 3},
		{"http_p95_ms", "HTTP p95 (ms)", 3},
		{"http_p99_ms", "HTTP p99 (ms)", 3},
		{"event_p95_ms", "Event p95 (ms)", 3},
		{"event_p99_ms", "Event p99 (ms)", 3},
		{"enforce_p95_ms", "Enforce p95 (ms)", 3},
		{"k6_fallback_rate", "Fallback Rate", 4},
		{"revoke_rt_p95_ms", "Revoke RT p95 (ms)", 3},
		{"revoke_rt_p99_ms", "Revoke RT p99 (ms)", 3},
		{"revoke_blocked", "Revoke Blocked", 1},
		{"revoke_leaked", "Revoke Leaked", 1},
		{"stale_conflict_ok", "Stale Conflict OK", 1},
		{"srv_evals_delta", "Evals", 0},
		{"srv_solver_ms_sum", "Solver Sum (ms)", 2},
		{"srv_cpu_sec_delta", "CPU Delta (s)", 3},
		{"cg_usage_sec", "Cgroup CPU (s)", 3},
		{"cg_nr_throttled", "Cgroup Throttles", 1},
		{"cg_throttled_sec", "Cgroup Throttled (s)", 3},
		{"cg_mem_peak_mb", "Cgroup Peak Mem (MB)", 2},
		{"heap_alloc_mb", "Heap (MB)", 2},
		{"sys_mb", "Sys (MB)", 2},
	}
	var activeMetrics []metricSpec
	for _, ms := range candidateMetrics {
		if _, ok := colIdx[ms.col]; ok {
			activeMetrics = append(activeMetrics, ms)
		}
	}

	var groupOrder []string
	seenGroup := map[string]bool{}
	// group -> engine -> rep -> row
	store := map[string]map[string]map[string][]string{}
	for _, row := range rows[1:] {
		g := row[gIdx]
		eng := row[eIdx]
		rep := row[rIdx]
		if !seenGroup[g] {
			seenGroup[g] = true
			groupOrder = append(groupOrder, g)
		}
		if store[g] == nil {
			store[g] = map[string]map[string][]string{}
		}
		if store[g][eng] == nil {
			store[g][eng] = map[string][]string{}
		}
		store[g][eng][rep] = row
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "## %s (%s vs %s)\n\n", *title, *compEngine, *baseEngine)
	fmt.Fprintf(&sb, "| Group | Metric | n | %s Mean±SD | %s Med [IQR] | %s Mean±SD | %s Med [IQR] | Ratio (%s/%s) [95%% Boot CI] | Wilcoxon p (r_rb) | Paired t p (Hedges g_z) |\n",
		*baseEngine, *baseEngine, *compEngine, *compEngine, *compEngine, *baseEngine)
	sb.WriteString("| :--- | :--- | ---: | :--- | :--- | :--- | :--- | :--- | :--- | :--- |\n")

	for _, g := range groupOrder {
		baseMap := store[g][*baseEngine]
		compMap := store[g][*compEngine]
		var reps []string
		for r := range baseMap {
			if _, ok := compMap[r]; ok {
				reps = append(reps, r)
			}
		}
		sort.Slice(reps, func(i, j int) bool {
			ai, errA := strconv.Atoi(reps[i])
			aj, errB := strconv.Atoi(reps[j])
			if errA == nil && errB == nil {
				return ai < aj
			}
			return reps[i] < reps[j]
		})
		if len(reps) == 0 {
			continue
		}

		for _, ms := range activeMetrics {
			cIdx := colIdx[ms.col]
			a := make([]float64, 0, len(reps))
			b := make([]float64, 0, len(reps))
			for _, r := range reps {
				va, err1 := strconv.ParseFloat(baseMap[r][cIdx], 64)
				vb, err2 := strconv.ParseFloat(compMap[r][cIdx], 64)
				if err1 == nil && err2 == nil {
					a = append(a, va)
					b = append(b, vb)
				}
			}
			st := SummarizePairs(a, b)
			fmt.Fprintf(&sb, "| %s | %s | %d | %s ± %s | %s [%s] | %s ± %s | %s [%s] | %sx [%s, %s] | %s (r=%s) | %s (g=%s) |\n",
				g, ms.label, st.N,
				fmtFloat(st.MeanA, ms.prec), fmtFloat(st.SDA, ms.prec),
				fmtFloat(st.MedA, ms.prec), fmtFloat(st.IQRA, ms.prec),
				fmtFloat(st.MeanB, ms.prec), fmtFloat(st.SDB, ms.prec),
				fmtFloat(st.MedB, ms.prec), fmtFloat(st.IQRB, ms.prec),
				fmtFloat(st.RatioMed, 3), fmtFloat(st.RatioCILo, 3), fmtFloat(st.RatioCIHi, 3),
				fmtFloat(st.WilcoxonP, 4), fmtFloat(st.RankBisR, 2),
				fmtFloat(st.PairedTP, 4), fmtFloat(st.HedgesGz, 2),
			)
		}
	}

	if *outPath != "" {
		if err := os.WriteFile(*outPath, []byte(sb.String()), 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "write output: %v\n", err)
			os.Exit(1)
		}
	} else {
		fmt.Print(sb.String())
	}
}

