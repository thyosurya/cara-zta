package main

import (
	"math"
	"testing"
)

func TestExactWilcoxon(t *testing.T) {
	// All 6 pairs positive -> exact two-sided p = 2/64 = 0.03125, r_rb = 1.0.
	p, r, nz := exactWilcoxon([]float64{1, 2, 3, 4, 5, 6})
	if nz != 6 {
		t.Fatalf("nz=%d want 6", nz)
	}
	if math.Abs(p-0.03125) > 1e-9 {
		t.Fatalf("p=%v want 0.03125", p)
	}
	if math.Abs(r-1.0) > 1e-9 {
		t.Fatalf("r=%v want 1.0", r)
	}

	// Symmetric mixed case with ties and zero dropped: diffs [2, -2, 0] -> nonZero=2, W+=W-=1.5 -> p=1.0, r=0.
	p2, r2, nz2 := exactWilcoxon([]float64{2, -2, 0})
	if nz2 != 2 || math.Abs(p2-1.0) > 1e-9 || math.Abs(r2) > 1e-9 {
		t.Fatalf("symmetric tie+zero failed: p=%v r=%v nz=%d", p2, r2, nz2)
	}
}

func TestPairedTTestCriticalValues(t *testing.T) {
	// df=5, two-sided alpha=0.05 critical t = 2.5705818.
	// Construct diffs of length 6 with mean/se = 2.5705818 -> e.g. diffs = [2.5705818*s + ...]
	// With n=6 and sd=sqrt(6): se = 1.0, so if mean = 2.5705818 then t = 2.5705818.
	// Vector with sample sd = sqrt(6): [0, 0, 0, sqrt(15)...] simpler: zero-mean vector with known sd, then shift.
	base := []float64{-3, -2, -1, 1, 2, 3} // sum=0, ss=28, sd=sqrt(28/5)
	sd := math.Sqrt(28.0 / 5.0)
	se := sd / math.Sqrt(6.0)
	targetMean := 2.5705818 * se
	diffs := make([]float64, 6)
	for i, v := range base {
		diffs[i] = v + targetMean
	}
	tStat, pVal, g := pairedTTest(diffs)
	if math.Abs(tStat-2.5705818) > 1e-5 {
		t.Fatalf("t=%v want 2.5705818", tStat)
	}
	if math.Abs(pVal-0.05) > 1e-5 {
		t.Fatalf("p=%v want 0.05", pVal)
	}
	if g <= 0 {
		t.Fatalf("expected positive Hedges g_z, got %v", g)
	}

	// Identical zero diffs should return p=1, t=0, g=0.
	t0, p0, g0 := pairedTTest([]float64{0, 0, 0, 0})
	if t0 != 0 || p0 != 1.0 || g0 != 0 {
		t.Fatalf("zero diffs got t=%v p=%v g=%v", t0, p0, g0)
	}
}

