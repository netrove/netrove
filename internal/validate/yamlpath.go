package validate

import (
	"regexp"
	"strconv"

	"go.yaml.in/yaml/v3"
)

var segmentRE = regexp.MustCompile(`([^.\[\]]+)|\[(\d+)\]`)

// LineOf returns the 1-based line of the value at path (such as
// spec.commands[1].run) inside a YAML document, or the line of the deepest
// existing parent when the field is missing, or 0 when unknown.
func LineOf(doc *yaml.Node, path string) int {
	n := doc
	if n != nil && n.Kind == yaml.DocumentNode && len(n.Content) > 0 {
		n = n.Content[0]
	}
	if n == nil {
		return 0
	}
	line := n.Line
	for _, m := range segmentRE.FindAllStringSubmatch(path, -1) {
		var next *yaml.Node
		switch {
		case m[1] != "" && n.Kind == yaml.MappingNode:
			for i := 0; i+1 < len(n.Content); i += 2 {
				if n.Content[i].Value == m[1] {
					next = n.Content[i+1]
					line = n.Content[i].Line
					break
				}
			}
		case m[2] != "" && n.Kind == yaml.SequenceNode:
			if i, _ := strconv.Atoi(m[2]); i < len(n.Content) {
				next = n.Content[i]
				line = next.Line
			}
		}
		if next == nil {
			return line
		}
		n = next
	}
	return line
}

// AddLines fills in Line for every field error from the YAML document.
func (e *Errors) AddLines(doc *yaml.Node) {
	for i := range e.Fields {
		if e.Fields[i].Line == 0 {
			e.Fields[i].Line = LineOf(doc, e.Fields[i].Field)
		}
	}
}
