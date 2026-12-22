package csp

import "cara-zta/internal/secctx"

// Stats counts solver work (plan §10.4).
type Stats struct {
	Evaluations   int // constraint evaluations
	StatusChanges int // evaluations that changed a constraint status
}

func (s *Stats) Add(o Stats) {
	s.Evaluations += o.Evaluations
	s.StatusChanges += o.StatusChanges
}

// Full evaluates every constraint in topological order (baseline B3).
func (m *Model) Full(snap *secctx.Snapshot) ([]Tri, Stats) {
	st := make([]Tri, m.Len())
	var s Stats
	for _, i := range m.order {
		st[i] = m.Eval(i, snap, st)
		s.Evaluations++
		if st[i] != Unknown {
			s.StatusChanges++
		}
	}
	return st, s
}

// Propagate re-evaluates the seed constraints in place (dependencies first) and
// only enqueues dependents of constraints whose status actually changed.
func (m *Model) Propagate(snap *secctx.Snapshot, st []Tri, seeds []int) Stats {
	s, _ := m.PropagateBudget(snap, st, seeds, -1)
	return s
}

// PropagateBudget is Propagate with a cap on constraint evaluations. It returns
// ok=false (leaving st partially updated and therefore unusable) if the budget
// would be exceeded; callers must then run a full solve. budget<0 means unlimited.
func (m *Model) PropagateBudget(snap *secctx.Snapshot, st []Tri, seeds []int, budget int) (Stats, bool) {
	var s Stats
	h := make([]int, 0, len(seeds)*2+4)
	queued := make([]bool, m.Len())
	rank := m.rank

	push := func(i int) {
		if queued[i] {
			return
		}
		queued[i] = true
		h = append(h, i)
		for k := len(h) - 1; k > 0; {
			p := (k - 1) / 2
			if rank[h[p]] <= rank[h[k]] {
				break
			}
			h[p], h[k] = h[k], h[p]
			k = p
		}
	}

	pop := func() int {
		top := h[0]
		last := h[len(h)-1]
		h = h[:len(h)-1]
		if len(h) > 0 {
			h[0] = last
			for k, n := 0, len(h); ; {
				l := 2*k + 1
				if l >= n {
					break
				}
				r := l + 1
				best := l
				if r < n && rank[h[r]] < rank[h[l]] {
					best = r
				}
				if rank[h[k]] <= rank[h[best]] {
					break
				}
				h[k], h[best] = h[best], h[k]
				k = best
			}
		}
		return top
	}

	for _, i := range seeds {
		push(i)
	}
	for len(h) > 0 {
		if budget >= 0 && s.Evaluations >= budget {
			return s, false
		}
		i := pop()
		queued[i] = false
		nv := m.Eval(i, snap, st)
		s.Evaluations++
		if nv != st[i] {
			st[i] = nv
			s.StatusChanges++
			for _, d := range m.dependents[i] {
				push(d)
			}
		}
	}
	return s, true
}
