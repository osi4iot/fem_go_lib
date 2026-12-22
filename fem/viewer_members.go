package fem

import "math"

// longestMember is the length of the longest member among the bars k: the bars in a straight line, one after another
// through nodes that no other of them reaches, count as one, as a beam that a mesher divides (GiD gives a frame of
// 5 m in bars of 0.25 m). The size of the diagrams follows it, and not the bars as they are divided.
func (m *Model) longestMember(bars []int) float64 {
	at := map[int][]int{} // the bars of each end node
	for i, k := range bars {
		el := m.elems[k]
		for _, n := range []int{el.nodes[0], el.nodes[len(el.nodes)-1]} {
			at[n] = append(at[n], i)
		}
	}
	parent := make([]int, len(bars))
	for i := range parent {
		parent[i] = i
	}
	var root func(i int) int
	root = func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	for _, two := range at {
		if len(two) != 2 {
			continue
		}
		a, b := m.elems[bars[two[0]]].bar, m.elems[bars[two[1]]].bar
		if math.Abs(a.axes[0].dot(b.axes[0])) > 1-1e-6 {
			parent[root(two[0])] = root(two[1])
		}
	}
	length := make([]float64, len(bars))
	longest := 0.0
	for i, k := range bars {
		r := root(i)
		length[r] += m.elems[k].bar.L
		longest = math.Max(longest, length[r])
	}
	return longest
}
