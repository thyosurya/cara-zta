// Package csp implements a three-valued constraint model and solvers (plan §4.5-4.6, 6).
package csp

import (
	"fmt"

	"cara-zta/internal/secctx"
)

// Tri is the three-valued result: proven true, proven false, or undecided.
// The zero value is Unknown (fail-safe).
type Tri uint8

const (
	Unknown Tri = iota
	True
	False
)

func (t Tri) String() string {
	switch t {
	case True:
		return "TRUE"
	case False:
		return "FALSE"
	}
	return "UNKNOWN"
}

// And3 is Kleene conjunction.
func And3(a, b Tri) Tri {
	if a == False || b == False {
		return False
	}
	if a == True && b == True {
		return True
	}
	return Unknown
}

// Constraint c_j. DependsOn lists constraints that must also hold (propagation edges).
// Pred is only invoked when every scope variable is OBSERVED.
type Constraint struct {
	ID        string
	Scope     []string
	Hard      bool
	Weight    float64 // used by soft constraints only
	DependsOn []string
	Pred      func(vals map[string]string) bool
}

// Model is the immutable CSP bound to a policy version V_p.
type Model struct {
	PolicyVersion uint64
	Constraints   []Constraint

	byID       map[string]int
	deps       [][]int
	dependents [][]int
	order      []int // topological order (dependencies first)
	rank       []int
}

// NewModel validates ids, dependencies, weights, and acyclicity.
func NewModel(policyVersion uint64, cs []Constraint) (*Model, error) {
	n := len(cs)
	m := &Model{
		PolicyVersion: policyVersion,
		Constraints:   append([]Constraint(nil), cs...),
		byID:          make(map[string]int, n),
		deps:          make([][]int, n),
		dependents:    make([][]int, n),
		rank:          make([]int, n),
	}
	for i, c := range m.Constraints {
		if c.ID == "" || c.Pred == nil {
			return nil, fmt.Errorf("csp: constraint %d needs ID and Pred", i)
		}
		if _, dup := m.byID[c.ID]; dup {
			return nil, fmt.Errorf("csp: duplicate constraint id %q", c.ID)
		}
		if !c.Hard && c.Weight < 0 {
			return nil, fmt.Errorf("csp: soft constraint %q has negative weight", c.ID)
		}
		m.byID[c.ID] = i
	}
	indeg := make([]int, n)
	for i, c := range m.Constraints {
		seenDep := make(map[int]bool, len(c.DependsOn))
		for _, d := range c.DependsOn {
			j, ok := m.byID[d]
			if !ok {
				return nil, fmt.Errorf("csp: %q depends on unknown %q", c.ID, d)
			}
			if seenDep[j] {
				continue
			}
			seenDep[j] = true
			m.deps[i] = append(m.deps[i], j)
			m.dependents[j] = append(m.dependents[j], i)
			indeg[i]++
		}
	}
	queue := []int{}
	for i := 0; i < n; i++ {
		if indeg[i] == 0 {
			queue = append(queue, i)
		}
	}
	for len(queue) > 0 {
		i := queue[0]
		queue = queue[1:]
		m.rank[i] = len(m.order)
		m.order = append(m.order, i)
		for _, d := range m.dependents[i] {
			if indeg[d]--; indeg[d] == 0 {
				queue = append(queue, d)
			}
		}
	}
	if len(m.order) != n {
		return nil, fmt.Errorf("csp: dependency cycle among constraints")
	}
	return m, nil
}

func (m *Model) Len() int                    { return len(m.Constraints) }
func (m *Model) Index(id string) (int, bool) { i, ok := m.byID[id]; return i, ok }
func (m *Model) Dependents(i int) []int      { return m.dependents[i] }
func (m *Model) Rank(i int) int              { return m.rank[i] }

// evalOwn evaluates a constraint over its scope only.
// INVALID scope signal on a hard constraint is a proven violation; any other
// non-OBSERVED signal (UNKNOWN/STALE/CONFLICTING) leaves the result undecided.
func (m *Model) evalOwn(c *Constraint, snap *secctx.Snapshot) Tri {
	vals := make(map[string]string, len(c.Scope))
	invalid, missing := false, false
	for _, name := range c.Scope {
		o := snap.Get(name)
		switch o.Status {
		case secctx.Observed:
			vals[name] = o.Value
		case secctx.Invalid:
			invalid = true
		default:
			missing = true
		}
	}
	if invalid {
		if c.Hard {
			return False
		}
		return Unknown
	}
	if missing {
		return Unknown
	}
	if c.Pred(vals) {
		return True
	}
	return False
}

// Eval computes constraint i given current statuses of its dependencies.
func (m *Model) Eval(i int, snap *secctx.Snapshot, st []Tri) Tri {
	t := m.evalOwn(&m.Constraints[i], snap)
	for _, d := range m.deps[i] {
		t = And3(t, st[d])
	}
	return t
}
