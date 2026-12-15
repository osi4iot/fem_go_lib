// Package gidmodel makes the model of fem (its JSON, fem/FORMAT.md) from what the problemtype of GiD (gid/femgo.gid)
// writes when it calculates: <project>.dat, the mesh and the groups, and <project>-tree.xml, its data tree.
package gidmodel

import (
	"bufio"
	"encoding/xml"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Mesh is what <project>.dat has: the nodes, the elements and the groups of GiD, by their numbers in GiD.
type Mesh struct {
	Nodes    map[int][3]float64
	Elements map[int]Element
	Groups   map[string]*Group
}

// Element of GiD: its type (Linear, Triangle, Quadrilateral, Tetrahedra, Hexahedra, Prism, Pyramid) and its nodes.
type Element struct {
	Type  string
	Nodes []int
}

// Group of GiD: its nodes and its elements.
type Group struct {
	Nodes, Elements []int
}

// ReadMesh reads <project>.dat:
//
//	femgo-gid 1
//	nodes
//	<id> <x> <y> <z>
//	end nodes
//	elements
//	<id> <type> <nnode> <n1> … <nnode>
//	end elements
//	group <name, as a Tcl list element>
//	nodes <id> <id> …
//	elements <id> <id> …
//	end group
func ReadMesh(r io.Reader) (*Mesh, error) {
	m := &Mesh{Nodes: map[int][3]float64{}, Elements: map[int]Element{}, Groups: map[string]*Group{}}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<30) // the ids of a group are one line
	line := 0
	fail := func(format string, a ...any) error {
		return fmt.Errorf("line %d of the mesh: %s", line, fmt.Sprintf(format, a...))
	}
	block := ""
	var group *Group
	first := true
	for sc.Scan() {
		line++
		text := strings.TrimSpace(sc.Text())
		if text == "" {
			continue
		}
		if first {
			first = false
			if !strings.HasPrefix(text, "femgo-gid ") {
				return nil, fail("this is not a file of the problemtype femgo of GiD (it does not begin with femgo-gid)")
			}
			continue
		}
		fields := strings.Fields(text)
		switch {
		case text == "end nodes" || text == "end elements" || text == "end group":
			block, group = "", nil
		case block == "" && text == "nodes":
			block = "nodes"
		case block == "" && text == "elements":
			block = "elements"
		case block == "" && strings.HasPrefix(text, "group "):
			name, err := tclWord(strings.TrimSpace(text[len("group "):]))
			if err != nil {
				return nil, fail("%v", err)
			}
			block, group = "group", &Group{}
			m.Groups[name] = group
		case block == "nodes":
			if len(fields) != 4 {
				return nil, fail("a node is its number and three coordinates")
			}
			id, err := strconv.Atoi(fields[0])
			if err != nil {
				return nil, fail("%v", err)
			}
			var p [3]float64
			for c := range 3 {
				if p[c], err = strconv.ParseFloat(fields[c+1], 64); err != nil {
					return nil, fail("%v", err)
				}
			}
			m.Nodes[id] = p
		case block == "elements":
			if len(fields) < 4 {
				return nil, fail("an element is its number, its type, its number of nodes and its nodes")
			}
			ids, err := ints(append([]string{fields[0], fields[2]}, fields[3:]...))
			if err != nil {
				return nil, fail("%v", err)
			}
			if ids[1] != len(ids)-2 {
				return nil, fail("element %d has %d nodes, not %d", ids[0], len(ids)-2, ids[1])
			}
			m.Elements[ids[0]] = Element{Type: fields[1], Nodes: ids[2:]}
		case block == "group" && (fields[0] == "nodes" || fields[0] == "elements"):
			ids, err := ints(fields[1:])
			if err != nil {
				return nil, fail("%v", err)
			}
			if fields[0] == "nodes" {
				group.Nodes = append(group.Nodes, ids...)
			} else {
				group.Elements = append(group.Elements, ids...)
			}
		default:
			return nil, fail("%q is not understood here", truncate(text))
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if first {
		return nil, fmt.Errorf("the mesh is empty")
	}
	return m, nil
}

func ints(fields []string) ([]int, error) {
	out := make([]int, len(fields))
	for i, f := range fields {
		v, err := strconv.Atoi(f)
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

func truncate(s string) string {
	if len(s) > 60 {
		return s[:60] + "…"
	}
	return s
}

// tclWord reads a name as Tcl writes it as an element of a list: in braces, or with backslashes before its special
// characters, or as it is.
func tclWord(s string) (string, error) {
	if strings.HasPrefix(s, "{") {
		if !strings.HasSuffix(s, "}") {
			return "", fmt.Errorf("the name %s is not closed", s)
		}
		return s[1 : len(s)-1], nil
	}
	if strings.HasPrefix(s, `"`) && strings.HasSuffix(s, `"`) && len(s) >= 2 {
		s = s[1 : len(s)-1]
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String(), nil
}

// Node is an element of the data tree of CustomLib: a container, a condition, a group of a condition, a blockdata or
// a value.
type Node struct {
	Tag      string
	Attrs    map[string]string
	Children []*Node
}

func (n *Node) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	n.Tag = start.Name.Local
	n.Attrs = map[string]string{}
	for _, a := range start.Attr {
		n.Attrs[a.Name.Local] = a.Value
	}
	for {
		tok, err := d.Token()
		if err != nil {
			return err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			c := &Node{}
			if err := c.UnmarshalXML(d, t); err != nil {
				return err
			}
			n.Children = append(n.Children, c)
		case xml.EndElement:
			return nil
		}
	}
}

// ReadTree reads the data tree.
func ReadTree(r io.Reader) (*Node, error) {
	var root Node
	d := xml.NewDecoder(r)
	d.Strict = false
	d.CharsetReader = func(_ string, input io.Reader) (io.Reader, error) { return input, nil }
	if err := d.Decode(&root); err != nil {
		return nil, fmt.Errorf("the data tree: %w", err)
	}
	return &root, nil
}

// find is the first element below n (at any depth) with that tag and that n attribute.
func (n *Node) find(tag, name string) *Node {
	for _, c := range n.Children {
		if c.Tag == tag && c.Attrs["n"] == name {
			return c
		}
		if f := c.find(tag, name); f != nil {
			return f
		}
	}
	return nil
}

// all are the elements below n (at any depth) with that tag and, if name is not "", that n attribute.
func (n *Node) all(tag, name string) []*Node {
	var out []*Node
	for _, c := range n.Children {
		if c.Tag == tag && (name == "" || c.Attrs["n"] == name) {
			out = append(out, c)
		}
		out = append(out, c.all(tag, name)...)
	}
	return out
}

// value is the v of the value of that name directly in n (or in its containers), "" if there is none.
func (n *Node) value(name string) string {
	if n == nil {
		return ""
	}
	for _, c := range n.Children {
		if c.Tag == "value" && c.Attrs["n"] == name {
			return strings.TrimSpace(c.Attrs["v"])
		}
	}
	for _, c := range n.Children {
		if c.Tag == "container" {
			if v := c.value(name); v != "" {
				return v
			}
		}
	}
	return ""
}
