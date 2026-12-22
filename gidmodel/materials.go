package gidmodel

import (
	"regexp"
	"strings"

	"github.com/osi4iot/fem_go_lib/fem"
)

// CustomMaterial is the first item of the list of materials in GiD: the values are given in the tree.
const CustomMaterial = "Custom material"

// UsualMaterialLabels are the usual materials as the list of GiD shows them, in the order of the table: the name and
// the id, "Aluminium alloy 6061-T6 (M011)". gid/femgo.gid/materials.txt is a copy, one a line (GiD splits a list at its
// commas, so they are semicolons).
func UsualMaterialLabels() []string {
	var out []string
	for _, k := range fem.KnownMaterials() {
		out = append(out, strings.ReplaceAll(k.Name, ",", ";")+" ("+k.ID+")")
	}
	return out
}

var labelID = regexp.MustCompile(`\((M\d+)\)$`)

// usualName is what femgo takes of the Material chosen in GiD: the id of a label of the list, or the name written
// (S275, C25/30 in a tree from before the list); "" for a custom material.
func usualName(v string) string {
	if v == "" || v == CustomMaterial {
		return ""
	}
	if m := labelID.FindStringSubmatch(v); m != nil {
		return m[1]
	}
	return v
}
