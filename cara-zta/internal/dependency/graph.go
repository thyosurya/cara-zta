// Package dependency maps context variables to the constraints that use them (plan §4.10).
package dependency

import (
	"sort"

	"cara-zta/internal/csp"
)

type Graph struct {
	m      *csp.Model
	varIdx map[string][]int
}

func Build(m *csp.Model) *Graph {
	g := &Graph{m: m, varIdx: map[string][]int{}}
	for i, c := range m.Constraints {
		for _, v := range c.Scope {
			g.varIdx[v] = append(g.varIdx[v], i)
		}
	}
	return g
}

// Knows reports whether any constraint uses the variable.
func (g *Graph) Knows(v string) bool { _, ok := g.varIdx[v]; return ok }

// Direct returns Affected(M): constraints whose scope intersects vars (sorted, unique).
func (g *Graph) Direct(vars []string) []int {
	seen := map[int]bool{}
	var out []int
	for _, v := range vars {
		for _, i := range g.varIdx[v] {
			if !seen[i] {
				seen[i] = true
				out = append(out, i)
			}
		}
	}
	sort.Ints(out)
	return out
}

// Closure extends Direct through constraint dependencies (an upper bound on
// the region that incremental propagation can touch).
func (g *Graph) Closure(vars []string) []int {
	out := g.Direct(vars)
	seen := make(map[int]bool, len(out))
	for _, i := range out {
		seen[i] = true
	}
	for k := 0; k < len(out); k++ {
		for _, d := range g.m.Dependents(out[k]) {
			if !seen[d] {
				seen[d] = true
				out = append(out, d)
			}
		}
	}
	sort.Ints(out)
	return out
}
