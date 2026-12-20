package fem

import (
	_ "embed"
	"encoding/csv"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// profilesCSV is the catalogue of steel profiles: a section takes its properties from a row with
// "shape": {"profile": "IPE 200"}. The sizes are the nominal ones of EN 10365 (I, H and channels), EN 10056-1 and
// DIN 1028 (angles), EN 10210-2 (hollow, hot finished) and EN 10219-2 (cold formed); the properties are calculated
// from them, with their fillets:
//   - local y is the depth, so that Iz, Zz and Avy are those of the bending about the strong axis;
//   - of an angle the axes are its principal ones: the local z is that of the larger inertia;
//   - J of the hollow ones is that of the formula of EN 10210-2, of the others that of Saint-Venant; warping is not
//     in the beam of the library, nor that the shear centre of a channel or of an angle is not its centroid;
//   - Avy and Avz are those of the shear deformation (the energy of the elastic shear stresses), not those of the
//     resistance of EN 1993-1-1;
//   - hy and hz are the sizes along the axes; P is the outer perimeter.
//
// gid/femgo.gid/profiles.csv is a copy, for the lists of GiD.
//
//go:embed profiles.csv
var profilesCSV string

// SteelProfile is a row of the catalogue, in SI units.
type SteelProfile struct {
	Series, Name         string
	H, B, Tw, Tf, R1, R2 float64
	A, Iz, Iy, J         float64
	Zz, Zy, Avy, Avz     float64
	Hy, Hz, P            float64
}

var steelProfiles, steelProfileNames = readProfiles(profilesCSV)

// SteelProfiles are the profiles of the catalogue, in its order: by series, from the smallest.
func SteelProfiles() []*SteelProfile { return steelProfiles }

// FindSteelProfile is the profile of a name, nil when it is not in the catalogue. It does not matter how it is
// spaced, nor the case, nor the decimal comma; HE 200 B is also HEB 200, INP 200 IPN 200 and L 100x10 L 100x100x10.
func FindSteelProfile(name string) *SteelProfile { return steelProfileNames[profileKey(name)] }

var (
	heName = regexp.MustCompile(`^he(\d+)(aa|a|b|m)$`)
	lName  = regexp.MustCompile(`^l([\d.]+)x([\d.]+)$`)
)

func profileKey(name string) string {
	k := strings.NewReplacer(" ", "", "\u00a0", "", "×", "x", "*", "x", ",", ".", "-", "").Replace(strings.ToLower(name))
	if m := heName.FindStringSubmatch(k); m != nil {
		return "he" + m[2] + m[1]
	}
	if m := lName.FindStringSubmatch(k); m != nil {
		return "l" + m[1] + "x" + m[1] + "x" + m[2]
	}
	if strings.HasPrefix(k, "inp") {
		return "ipn" + k[3:]
	}
	return k
}

func readProfiles(text string) ([]*SteelProfile, map[string]*SteelProfile) {
	rows, err := csv.NewReader(strings.NewReader(text)).ReadAll()
	if err != nil {
		panic("profiles.csv: " + err.Error())
	}
	var all []*SteelProfile
	names := map[string]*SteelProfile{}
	for _, row := range rows[1:] {
		p := &SteelProfile{Series: row[0], Name: row[1]}
		for i, c := range []struct {
			to   *float64
			unit float64
		}{{&p.H, 1e-3}, {&p.B, 1e-3}, {&p.Tw, 1e-3}, {&p.Tf, 1e-3}, {&p.R1, 1e-3}, {&p.R2, 1e-3},
			{&p.A, 1e-4}, {&p.Iz, 1e-8}, {&p.Iy, 1e-8}, {&p.J, 1e-8}, {&p.Zz, 1e-6}, {&p.Zy, 1e-6},
			{&p.Avy, 1e-4}, {&p.Avz, 1e-4}, {&p.Hy, 1e-3}, {&p.Hz, 1e-3}, {&p.P, 1}} {
			v, err := strconv.ParseFloat(row[2+i], 64)
			if err != nil {
				panic(fmt.Sprintf("profiles.csv: %s: %v", p.Name, err))
			}
			*c.to = v * c.unit
		}
		key := profileKey(p.Name)
		if names[key] != nil {
			panic("profiles.csv: " + p.Name + " twice")
		}
		names[key] = p
		all = append(all, p)
	}
	return all, names
}

// unknownProfile tells those of the catalogue that begin as the name, or else its series.
func unknownProfile(name string) string {
	key := profileKey(name)
	if i := strings.IndexAny(key, "0123456789"); i >= 0 {
		key = key[:i]
	}
	var like, series []string
	for _, p := range steelProfiles {
		if k := profileKey(p.Name); key != "" && k[:strings.IndexAny(k, "0123456789")] == key {
			like = append(like, p.Name)
		}
		if len(series) == 0 || series[len(series)-1] != p.Series {
			series = append(series, p.Series)
		}
	}
	if len(like) == 0 {
		return fmt.Sprintf("%q is not in the catalogue of steel profiles, whose series are %s", name, strings.Join(series, ", "))
	}
	if len(like) > 30 {
		like = append(like[:30:30], "…")
	}
	return fmt.Sprintf("%q is not in the catalogue of steel profiles; it has %s", name, strings.Join(like, ", "))
}

// section has the properties of the profile. A round one is a tube, with the stresses in its section.
func (p *SteelProfile) section() Section {
	return Section{A: p.A, Iz: p.Iz, Iy: p.Iy, J: p.J, Hy: p.Hy, Hz: p.Hz, P: p.P, Zy: p.Zy, Zz: p.Zz}
}

func (p *SteelProfile) round() bool { return strings.HasPrefix(p.Series, "CHS") }
