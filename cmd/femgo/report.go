package main

import (
	"fmt"
	"io"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/osi4iot/fem_go_lib/fem"
)

// report writes the summary of a result: how the calculation went (its convergence, the path, the time steps) and what
// it found (the largest values, the loads and the reactions, the modes, the buckling factors), the nodes and elements
// named by num.
func report(w io.Writer, r *fem.Result, num numbers) {
	if r == nil {
		return
	}
	fmt.Fprintln(w, "")
	fmt.Fprintln(w, "Summary")
	line := func(format string, args ...any) { fmt.Fprintf(w, "  "+format+"\n", args...) }
	line("%s analysis: %d equations (%d degrees of freedom), %s, %s", r.Analysis, r.FreeDOFs, r.DOFs, r.Solver, fem.Seconds(r.TimeMs/1000))
	if c := r.Convergence; c != nil {
		state := "converged"
		switch {
		case c.TimedOut:
			state = fmt.Sprintf("stopped by the time limit at load %.4g", c.Load)
		case !c.Converged && c.Load < 1:
			state = fmt.Sprintf("NOT converged: it reached load %.4g", c.Load)
		case !c.Converged:
			state = "NOT converged"
		}
		line("Newton: %d iterations in %d stages, residual %.2e; %s", c.Iterations, c.Stages, c.Residual, state)
	}
	if n := len(r.Path); n > 0 {
		top := 0.0
		for _, p := range r.Path {
			top = math.Max(top, p.Load)
		}
		line("Path: %d load steps; last load %.4g (value %.4g), highest %.4g", n, r.Path[n-1].Load, r.Path[n-1].Value, top)
		if n <= 200 {
			line("  %-10s %-10s %-10s %s", "load", "iterations", "residual", "value")
			for _, p := range r.Path {
				unstable := ""
				if p.Unstable > 0 {
					unstable = fmt.Sprintf("  unstable (%d)", p.Unstable)
				}
				line("  %-10.4g %-10d %-10.2e %.4g%s", p.Load, p.Iterations, p.Residual, p.Value, unstable)
			}
		}
	}
	for _, c := range r.Critical {
		line("Critical point (%s) at load %.4g, value %.4g", c.Kind, c.Load, c.Value)
	}
	if p := r.Plastic; p != nil {
		if p.Mechanism {
			line("Plastic collapse (or a limit load) at %.4g times the loads", p.Peak)
		} else {
			line("No collapse up to %.4g times the loads", p.Peak)
		}
		if p.Hinges > 0 {
			line("Plastic hinges: %d of %d yielded", p.Yielded, p.Hinges)
			for _, h := range p.Sequence[:min(len(p.Sequence), 50)] {
				line("  %d. at load %.4g, in element %d, node %d", h.Order, h.Load, num.element(h.Element), num.node(h.Node))
			}
		}
		if p.Points > 0 {
			line("Points of integration that yielded: %d of %d (%d yielding at the end); largest plastic strain %.3g", p.YieldedPoints, p.Points, p.YieldingPoints, p.MaxPlasticStrain)
		}
	}
	if n := len(r.Time); n > 0 {
		line("Time: %d instants kept, from %.4g to %.4g s", n, r.Time[0], r.Time[n-1])
	}
	if e := r.Explicit; e != nil {
		line("Explicit: steps of %.3g s (stable %.3g s), up to %d substeps a step", e.Dt, e.Stable, e.Substeps)
	}
	if e := r.Energy; e != nil {
		line("Energy balance: %.3g", e.Balance)
	}
	if len(r.Modes) > 0 {
		shown := min(len(r.Modes), 20)
		for k, md := range r.Modes[:shown] {
			period := ""
			if md.Period != nil {
				period = fmt.Sprintf(", T = %.4g s", *md.Period)
			}
			rigid := ""
			if md.Rigid {
				rigid = " (rigid body)"
			}
			line("Mode %d: f = %.5g Hz%s%s", k+1, md.F, period, rigid)
		}
		if shown < len(r.Modes) {
			line("… %d modes more", len(r.Modes)-shown)
		}
	}
	for k, b := range r.Buckling {
		line("Buckling %d: load factor %.5g", k+1, b.Factor)
	}
	for _, c := range r.Combinations {
		state := ""
		if c.Converged != nil && !*c.Converged {
			state = " (NOT converged)"
		}
		line("Combination %s: %s%s", c.Name, c.Expression, state)
	}
	if c := r.Contact; c != nil {
		for k, p := range c.Pairs {
			slipping := ""
			if p.Slipping > 0 {
				slipping = fmt.Sprintf(", %d slipping", p.Slipping)
			}
			reach := ""
			if p.OutOfReach > 0 {
				reach = fmt.Sprintf(", %d out of reach", p.OutOfReach)
			}
			line("Contact %d: %d of %d slave nodes in contact%s%s; largest pressure %.5g; force of the master on the slave (%.5g, %.5g, %.5g)",
				k+1, p.Active, p.Nodes, slipping, reach, p.MaxPressure, p.Force[0], p.Force[1], p.Force[2])
			if p.MaxWear > 0 {
				line("Contact %d: deepest wear %.4g, volume worn %.4g", k+1, p.MaxWear, p.WornVolume)
			}
		}
	}
	if s := r.Summary; s != nil {
		if s.CriticalFactor != nil && len(r.Buckling) == 0 {
			line("Critical load factor: %.5g", *s.CriticalFactor)
		}
		if len(s.Applied) > 0 || len(s.Reactions) > 0 {
			line("Applied loads: %s", components(s.Applied))
			line("Reactions:     %s", components(s.Reactions))
			line("Equilibrium error: %.2e", s.Equilibrium)
		}
		if len(s.Max) > 0 {
			line("Largest values:")
			for _, k := range sortedFields(s.Max) {
				p := s.Max[k]
				line("  %-14s %12.5g%s", num.field(k), p.Value, where(p, num))
			}
		}
		for _, p := range s.Peaks {
			at := ""
			if p.Node != nil {
				at = fmt.Sprintf(" at node %d", num.node(*p.Node))
			} else if p.Element != nil {
				at = fmt.Sprintf(" in element %d", num.element(*p.Element))
			}
			if p.Time != nil {
				at += fmt.Sprintf(", t = %.4g s", *p.Time)
			}
			line("Peak of %s: %.5g%s", num.field(p.Field), p.Value, at)
		}
	}
	for _, w := range r.Warnings {
		line("Warning: %s", w)
	}
}

// components writes a map of components (fx, fy, mz…) in their usual order.
func components(m map[string]float64) string {
	if len(m) == 0 {
		return "none"
	}
	var parts []string
	for _, k := range sortedFields(m) {
		parts = append(parts, fmt.Sprintf("%s = %.5g", k, m[k]))
	}
	return strings.Join(parts, ", ")
}

// sortedFields gives the keys of a map: the forces and displacements in their order, then the rest by name.
func sortedFields[V any](m map[string]V) []string {
	order := []string{"fx", "fy", "fz", "mx", "my", "mz", "ux", "uy", "uz", "rx", "ry", "rz", "u", "T", "N", "Vy", "Vz", "My", "Mz"}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := slices.Index(order, keys[i]), slices.Index(order, keys[j])
		switch {
		case a >= 0 && b >= 0:
			return a < b
		case a >= 0 || b >= 0:
			return a >= 0
		}
		return keys[i] < keys[j]
	})
	return keys
}

// where tells where a peak is.
func where(p fem.Peak, num numbers) string {
	switch {
	case p.Node != nil:
		return fmt.Sprintf("  at node %d", num.node(*p.Node))
	case p.Element != nil && p.X != nil:
		return fmt.Sprintf("  in element %d, x = %.4g", num.element(*p.Element), *p.X)
	case p.Element != nil:
		return fmt.Sprintf("  in element %d", num.element(*p.Element))
	}
	return ""
}

// numbers name the nodes and the elements of a model: by the numbers of GiD (gidmodel.Run), or by their index from first
// (0 as in the JSON model).
type numbers struct {
	first           int
	nodes, elements []int
	gid             bool // the forces with their names in the postprocess of GiD
	every           int  // fem.GiDOptions
	without         []string
}

// field is the name of a largest value. In GiD those of the bars and the shells in their local axes end in ', and the
// shears are Q (the Vy of the results of fem is Qy').
func (n numbers) field(k string) string {
	if !n.gid {
		return k
	}
	switch k {
	case "Vy", "Vz":
		return "Q" + k[1:] + "'"
	case "My", "Mz":
		return k + "'"
	case "shell Nx", "shell Ny", "shell Nxy", "shell Mx", "shell My", "shell Mxy":
		return k + "'"
	}
	return k
}

func (n numbers) node(i int) int {
	if i < len(n.nodes) {
		return n.nodes[i]
	}
	return i + n.first
}

func (n numbers) element(k int) int {
	if k < len(n.elements) {
		return n.elements[k]
	}
	return k + n.first
}
