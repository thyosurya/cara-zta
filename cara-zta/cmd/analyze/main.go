// Command analyze summarizes bench CSVs: paired (per-rep) ratios of each engine vs B3_full.
package main

import (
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

type key struct{ graph, level string }

type ukey struct {
	gs  int
	rep int
}

func median(x []float64) float64 {
	s := append([]float64(nil), x...)
	sort.Float64s(s)
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

func bootCI(x []float64, seed int64) (float64, float64) {
	rng := rand.New(rand.NewSource(seed))
	meds := make([]float64, 2000)
	for i := range meds {
		r := make([]float64, len(x))
		for j := range r {
			r[j] = x[rng.Intn(len(x))]
		}
		meds[i] = median(r)
	}
	sort.Float64s(meds)
	return meds[49], meds[1949]
}

// dz is Cohen's d_z of log(ratio) against 0 (no change).
func dz(x []float64) float64 {
	n := float64(len(x))
	var m, ss float64
	l := make([]float64, len(x))
	for i, v := range x {
		if v <= 0 {
			return math.NaN()
		}
		l[i] = math.Log(v)
		m += l[i]
	}
	m /= n
	for _, v := range l {
		ss += (v - m) * (v - m)
	}
	sd := math.Sqrt(ss / (n - 1))
	if sd == 0 {
		return math.NaN()
	}
	return m / sd
}

func main() {
	in := flag.String("in", "", "input CSV")
	out := flag.String("out", "", "output markdown")
	flag.Parse()
	f, err := os.Open(*in)
	if err != nil {
		panic(err)
	}
	rows, _ := csv.NewReader(f).ReadAll()
	h := map[string]int{}
	for i, c := range rows[0] {
		h[c] = i
	}
	level := rows[0][4]
	type rec struct{ eval, ns, fb, mism, unsafe, over float64 }
	gsCol, hasGS := h["graph_seed"]
	unCol, hasUn := h["unsafe_allows"]
	ovCol, hasOv := h["over_denies"]
	data := map[key]map[string]map[ukey]rec{}
	var keys []key
	var engOrder []string
	seenEng := map[string]bool{"B3_full": true}
	for _, r := range rows[1:] {
		k := key{r[h["graph"]], r[4]}
		if data[k] == nil {
			data[k] = map[string]map[ukey]rec{}
			keys = append(keys, k)
		}
		eng := r[h["engine"]]
		if !seenEng[eng] {
			seenEng[eng] = true
			engOrder = append(engOrder, eng)
		}
		if data[k][eng] == nil {
			data[k][eng] = map[ukey]rec{}
		}
		rep, _ := strconv.Atoi(r[h["rep"]])
		ev, _ := strconv.ParseFloat(r[h["evaluations"]], 64)
		ns, _ := strconv.ParseFloat(r[h["ns_per_update"]], 64)
		fb, _ := strconv.ParseFloat(r[h["fallbacks"]], 64)
		mm, _ := strconv.ParseFloat(r[h["decision_mismatches"]], 64)
		var un, ov float64
		if hasUn {
			un, _ = strconv.ParseFloat(r[unCol], 64)
		}
		if hasOv {
			ov, _ = strconv.ParseFloat(r[ovCol], 64)
		}
		gs := 0
		if hasGS {
			gs, _ = strconv.Atoi(r[gsCol])
		}
		data[k][eng][ukey{gs, rep}] = rec{ev, ns, fb, mm, un, ov}
	}
	var sb strings.Builder
	if hasUn {
		fmt.Fprintf(&sb, "| graph | %s | engine | n | evals ratio (median) | evals 95%% CI | time ratio (median) | time 95%% CI | fallbacks/run | mismatches/run | unsafe_allows/run | over_denies/run |\n|---|---|---|---|---|---|---|---|---|---|---|---|\n", level)
	} else {
		fmt.Fprintf(&sb, "| graph | %s | engine | n | evals ratio (median) | evals 95%% CI | time ratio (median) | time 95%% CI | time min..max | dz(log time) | fallbacks/run | mismatches |\n|---|---|---|---|---|---|---|---|---|---|---|---|\n", level)
	}
	for _, k := range keys {
		for _, eng := range engOrder {
			// Unit of analysis = graph instance when multiple graph seeds exist, else rep.
			pe, pt := map[int][]float64{}, map[int][]float64{}
			var fb, mm, un, ov float64
			cnt := 0
			for uk, b := range data[k]["B3_full"] {
				p, ok := data[k][eng][uk]
				if !ok {
					continue
				}
				unit := uk.gs
				if len(pe) == 0 && uk.gs == 0 {
					// When only 1 graph_seed is used, group by rep if graph_seed is constant.
				}
				pe[unit] = append(pe[unit], p.eval/b.eval)
				pt[unit] = append(pt[unit], p.ns/b.ns)
				fb += p.fb
				mm += p.mism
				un += p.unsafe
				ov += p.over
				cnt++
			}
			// If only 1 graph seed was run, use per-rep values as the sample.
			var er, tr []float64
			if len(pe) == 1 {
				for _, v := range pe {
					er = append(er, v...)
				}
				for _, v := range pt {
					tr = append(tr, v...)
				}
			} else {
				for gs := range pe {
					er = append(er, median(pe[gs]))
					tr = append(tr, median(pt[gs]))
				}
			}
			sort.Float64s(er)
			sort.Float64s(tr)
			if len(er) < 2 {
				continue
			}
			el, eh := bootCI(er, 1)
			tl, th := bootCI(tr, 2)
			mn, mx := tr[0], tr[0]
			for _, v := range tr {
				mn, mx = math.Min(mn, v), math.Max(mx, v)
			}
			if hasUn {
				fmt.Fprintf(&sb, "| %s | %s | %s | %d | %.3f | %.3f..%.3f | %.3f | %.3f..%.3f | %.1f | %.1f | %.1f | %.1f |\n",
					k.graph, k.level, eng, len(er), median(er), el, eh, median(tr), tl, th, fb/float64(cnt), mm/float64(cnt), un/float64(cnt), ov/float64(cnt))
			} else {
				fmt.Fprintf(&sb, "| %s | %s | %s | %d | %.3f | %.3f..%.3f | %.3f | %.3f..%.3f | %.2f..%.2f | %.2f | %.1f | %.0f |\n",
					k.graph, k.level, eng, len(er), median(er), el, eh, median(tr), tl, th, mn, mx, dz(tr), fb/float64(cnt), mm)
			}
		}
	}
	os.WriteFile(*out, []byte(sb.String()), 0o644)
	fmt.Print(sb.String())
}
