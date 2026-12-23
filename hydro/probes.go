package hydro

import "math"

// ProbeResult is the water at a probe: its depth (m) and speed (m/s) at each state kept (null: outside, NaN in Go),
// the greatest of each, and the second the water arrived (-1: it did not)
type ProbeResult struct {
	Name     string    `json:"name"`
	I        int       `json:"i"`
	J        int       `json:"j"`
	Depth    []float64 `json:"depth"`
	Speed    []float64 `json:"speed"`
	MaxDepth float64   `json:"maxDepth"`
	MaxSpeed float64   `json:"maxSpeed"`
	Arrival  float64   `json:"arrival"`
}

// ProbeResults is the water at the probes of a model, from its result
func ProbeResults(m *Model, r *Result) []ProbeResult {
	out := make([]ProbeResult, 0, len(m.Probes))
	round := func(x float32) float64 {
		if math.IsNaN(float64(x)) {
			return 0
		}
		return math.Round(float64(x)*1000) / 1000
	}
	for _, p := range m.Probes {
		c := p.J*m.Nx + p.I
		pr := ProbeResult{Name: p.Name, I: p.I, J: p.J, Depth: make([]float64, len(r.Times)), Speed: make([]float64, len(r.Times)), Arrival: -1}
		for t := range r.Times {
			pr.Depth[t], pr.Speed[t] = round(r.Depth[t][c]), round(r.Speed[t][c])
		}
		if c < len(r.MaxDepth) {
			pr.MaxDepth, pr.MaxSpeed = round(r.MaxDepth[c]), round(r.MaxSpeed[c])
			if a := r.Arrival[c]; !math.IsNaN(float64(a)) && a >= 0 {
				pr.Arrival = float64(a)
			}
		}
		out = append(out, pr)
	}
	return out
}
