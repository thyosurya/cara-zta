package gen

import (
	"testing"

	"cara-zta/internal/dependency"
	"cara-zta/internal/secctx"
)

func TestAllPresetGraphConfigsValidAndDeterministic(t *testing.T) {
	all := make([]GraphConfig, 0, 25)
	all = append(all, Scales()...)
	all = append(all, HubScales()...)
	all = append(all, DepScales()...)
	all = append(all, Topologies()...)

	for _, cfg := range all {
		m1, snap1, err := Build(cfg)
		if err != nil {
			t.Fatalf("%s build failed: %v", cfg.Name, err)
		}
		m2, _, err := Build(cfg)
		if err != nil {
			t.Fatalf("%s second build failed: %v", cfg.Name, err)
		}
		if m1.Len() != cfg.Constraints {
			t.Fatalf("%s constraints=%d want %d", cfg.Name, m1.Len(), cfg.Constraints)
		}
		for i := 0; i < cfg.Vars; i++ {
			if snap1.Get(VarName(i)).Status != secctx.Observed {
				t.Fatalf("%s var %s status=%v want Observed", cfg.Name, VarName(i), snap1.Get(VarName(i)).Status)
			}
		}
		for i := range m1.Constraints {
			if m1.Constraints[i].ID != m2.Constraints[i].ID ||
				len(m1.Constraints[i].Scope) != len(m2.Constraints[i].Scope) ||
				len(m1.Constraints[i].DependsOn) != len(m2.Constraints[i].DependsOn) {
				t.Fatalf("%s non-deterministic at constraint %d", cfg.Name, i)
			}
		}
	}
}

func TestTopologiesStructuralProperties(t *testing.T) {
	topos := map[string]GraphConfig{}
	for _, tc := range Topologies() {
		topos[tc.Name] = tc
	}

	// 1. Zipf hub topology concentrates degree strongly on low-index variables.
	mZipf, _, err := Build(topos["T2_zipf_hub"])
	if err != nil {
		t.Fatal(err)
	}
	gZipf := dependency.Build(mZipf)
	top5Count, tail50Count := 0, 0
	for i := 0; i < 5; i++ {
		top5Count += len(gZipf.Direct([]string{VarName(i)}))
	}
	for i := 200; i < 250; i++ {
		tail50Count += len(gZipf.Direct([]string{VarName(i)}))
	}
	if float64(top5Count)/5.0 <= 5.0*(float64(tail50Count)/50.0) {
		t.Fatalf("Zipf top5 avg (%v) not strongly >5x tail50 avg (%v)", float64(top5Count)/5.0, float64(tail50Count)/50.0)
	}

	// 2. Multi-parent DAG contains constraints with >1 parent dependency.
	mMP, _, err := Build(topos["T3_multiparent_dag"])
	if err != nil {
		t.Fatal(err)
	}
	multiCount := 0
	for _, c := range mMP.Constraints {
		if len(c.DependsOn) > 1 {
			multiCount++
		}
	}
	if multiCount < 20 {
		t.Fatalf("expected >=20 multi-parent constraints in T3_multiparent_dag, got %d", multiCount)
	}

	// 3. Clustered topology keeps majority of constraints strictly intra-cluster.
	cfgCl := topos["T4_clustered"]
	mCl, _, err := Build(cfgCl)
	if err != nil {
		t.Fatal(err)
	}
	varClSize := cfgCl.Vars / cfgCl.Clusters
	intra := 0
	for i, c := range mCl.Constraints {
		cl := i % cfgCl.Clusters
		allLocal := true
		for _, vn := range c.Scope {
			var vi int
			_, _ = parseVarIdx(vn, &vi)
			if vi/varClSize != cl && !(cl == cfgCl.Clusters-1 && vi >= cl*varClSize) {
				allLocal = false
				break
			}
		}
		if allLocal {
			intra++
		}
	}
	if float64(intra)/float64(mCl.Len()) < 0.70 {
		t.Fatalf("clustered intra-cluster constraint share too low: %d/%d", intra, mCl.Len())
	}
}

func parseVarIdx(s string, out *int) (int, bool) {
	if len(s) < 2 || s[0] != 'v' {
		return 0, false
	}
	n := 0
	for i := 1; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
		n = n*10 + int(s[i]-'0')
	}
	*out = n
	return n, true
}
