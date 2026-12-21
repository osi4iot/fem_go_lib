package fem

// The stiffness of each solid element (a TETRA10 has 30×30 values) is kept in its piece after it is added to the matrix:
// the reactions and much of what follows the solution read it. In a large mesh solved by the iterative solver the pieces
// take more than the matrix and its multigrid, at the same time. So in its static analysis they are set aside once
// added, and made again (each element reads only the model, as when the system was made) when the multigrid has been
// given back: the memory of the analysis is then the larger of the two, not their sum.

// shedValues: from these values of the stiffness of the solid elements (some 128 MB) they are set aside.
var shedValues = 1 << 24

// sheds tells whether the static analysis of s sets aside the stiffness of its solid elements while it solves (shed).
// The analyses that solve again with other loads (combinations, superposition, unilateral supports) keep it, and so
// does the contact, whose pieces are transformed copies.
func (s *system) sheds() bool {
	m := s.m
	return s.iterative != nil && m.structural() && m.Analysis == "static" && !m.geo.on && !m.plastic && !m.contactNL &&
		m.uni == nil && len(m.combos) == 0 && !m.superposed && s.tie == nil && len(m.contacts) == 0 && !m.heatBent() &&
		s.solidValues() >= shedValues
}

// solidValues are the values of the stiffness of the solid elements.
func (s *system) solidValues() int {
	n := 0
	for k, el := range s.m.elems {
		if p := s.byElem[k]; p != nil && el.typ.kind == kindSolid {
			n += len(p.k)
		}
	}
	return n
}

// piecesMB is the memory of the pieces of the elements and supports: their stiffness, loads and degrees of freedom.
func (s *system) piecesMB() float64 {
	values := 0
	for _, list := range [][]*piece{s.pieces, s.springs, s.jointK} {
		for _, p := range list {
			values += len(p.k) + len(p.f) + len(p.dofs)
		}
	}
	return float64(values) * 8 / (1 << 20)
}

// shed sets aside the stiffness of the solid elements, which is already in the matrix.
func (s *system) shed() {
	for k, el := range s.m.elems {
		if p := s.byElem[k]; p != nil && el.typ.kind == kindSolid && p.k != nil {
			p.k = nil
			s.shedElems = append(s.shedElems, k)
		}
	}
}

// restore makes again the stiffness set aside, among several goroutines as elementPieces.
func (s *system) restore() {
	parallelFor(len(s.shedElems), 32, func(i int) {
		k := s.shedElems[i]
		s.byElem[k].k = s.m.solidPiece(s.m.elems[k]).k
	})
	s.shedElems = nil
}
