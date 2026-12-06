package compilation

import (
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
)

const templatePathBytes = 256

const templateInputImport = ". Then import the corrected input with bootwright context update --name <context> --input-dir <dir>"

// Read the authored syntax before inheritance or normalization can copy its
// values into another object's requests. Walk native maps as authored while
// keeping arbitrary key text out of diagnostic paths.
func (d *decoder) refuseTemplateSyntax(node *desiredstate.Node, shape *api.Shape, path []string) {
	if node == nil || d.sink.stopped() {
		return
	}
	if shape == nil {
		shape = &api.Shape{}
	}
	for _, alternative := range shape.Alternatives {
		if acceptsNode(alternative, node) {
			shape = alternative
			break
		}
	}
	switch node.Kind {
	case desiredstate.MappingKind:
		for i := 0; i+1 < len(node.Content) && !d.sink.stopped(); i += 2 {
			key, child := node.Content[i], node.Content[i+1]
			if scalarType(key) != api.String {
				continue
			}
			if marker, _ := desiredstate.FirstTemplateDelimiter(key.Value); marker != "" {
				d.fail(key, "api.value", templatePath(path), "a mapping key holds the template delimiter "+strconv.Quote(marker),
					"remove the delimiter from the key"+templateInputImport)
				continue
			}
			if desiredstate.AnsibleReservedMappingKey(key.Value) {
				d.fail(key, "api.value", templatePath(append(path, "."+key.Value)), "the authored mapping key "+strconv.Quote(key.Value)+" is reserved by ansible-core",
					"remove the reserved key"+templateInputImport)
				continue
			}
			part, childShape := "[key "+strconv.Itoa(i/2+1)+"]", shape.Element
			if shape.KindDefaults {
				kind := api.Kind(key.Value)
				if kind == api.Secret {
					continue
				}
				childShape = api.Schema(kind)
				if childShape != nil {
					part = "." + string(kind)
				}
			} else if field, found := shape.Field(key.Value); found {
				if field.Class == api.FieldInert {
					continue
				}
				part, childShape = "."+field.Name, field.Shape
			}
			d.refuseTemplateSyntax(child, childShape, append(path, part))
		}
	case desiredstate.SequenceKind:
		for index, child := range node.Content {
			if d.sink.stopped() {
				break
			}
			d.refuseTemplateSyntax(child, shape.Element, append(path, "["+strconv.Itoa(index)+"]"))
		}
	case desiredstate.ScalarKind:
		if scalarType(node) != api.String {
			return
		}
		if marker, offset := desiredstate.FirstTemplateDelimiter(node.Value); marker != "" {
			message := "the authored value holds the template delimiter " + strconv.Quote(marker)
			if strings.Contains(node.Value, "\n") {
				message += " at line " + strconv.Itoa(strings.Count(node.Value[:offset], "\n")+1) + " of the value"
			}
			d.fail(node, "api.value", templatePath(path), message, "remove the delimiter"+templateInputImport)
		}
	}
}

func templatePath(parts []string) string {
	var path strings.Builder
	path.WriteByte('$')
	const tail = "[...]"
	for index, part := range parts {
		room := templatePathBytes - path.Len()
		if index+1 < len(parts) {
			room -= len(tail)
		}
		if len(part) > room {
			path.WriteString(tail)
			break
		}
		path.WriteString(part)
	}
	return path.String()
}
