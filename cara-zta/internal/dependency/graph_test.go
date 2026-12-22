package dependency

import (
	"reflect"
	"testing"

	"cara-zta/internal/csp"
)

func TestDirectAndClosure(t *testing.T) {
	p := func(map[string]string) bool { return true }
	m, err := csp.NewModel(1, []csp.Constraint{
		{ID: "c0", Scope: []string{"a"}, Pred: p},
		{ID: "c1", Scope: []string{"b"}, DependsOn: []string{"c0"}, Pred: p},
		{ID: "c2", Scope: []string{"c"}, DependsOn: []string{"c1"}, Pred: p},
		{ID: "c3", Scope: []string{"a", "d"}, Pred: p},
		{ID: "c4", Scope: []string{"e"}, Pred: p},
	})
	if err != nil {
		t.Fatal(err)
	}
	g := Build(m)
	if got := g.Direct([]string{"a"}); !reflect.DeepEqual(got, []int{0, 3}) {
		t.Fatalf("direct=%v", got)
	}
	if got := g.Closure([]string{"a"}); !reflect.DeepEqual(got, []int{0, 1, 2, 3}) {
		t.Fatalf("closure=%v", got)
	}
	if got := g.Direct([]string{"a", "d"}); !reflect.DeepEqual(got, []int{0, 3}) {
		t.Fatalf("dedup=%v", got)
	}
	if got := g.Closure([]string{"e"}); !reflect.DeepEqual(got, []int{4}) {
		t.Fatalf("closure e=%v", got)
	}
	if !g.Knows("a") || g.Knows("zzz") {
		t.Fatal("Knows")
	}
	if len(g.Direct([]string{"zzz"})) != 0 {
		t.Fatal("unknown var has no constraints")
	}
}
