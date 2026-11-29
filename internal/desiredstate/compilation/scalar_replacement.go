package compilation

import (
	"bytes"
	"context"
	"slices"
	"unicode/utf8"

	"github.com/crmarques/bootwright/internal/desiredstate"
)

func (c Compiler) ProvePlainScalarReplacement(ctx context.Context, before, after desiredstate.SourceFile, target desiredstate.ScalarReplacement) bool {
	if c.parser == nil || target.Before == target.After {
		return false
	}
	left, ok := c.plainScalar(ctx, before, target, target.Before)
	if !ok {
		return false
	}
	right, ok := c.plainScalar(ctx, after, target, target.After)
	return ok && bytes.Equal(left.prefix, right.prefix) && bytes.Equal(left.suffix, right.suffix)
}

type scalarSurroundings struct {
	prefix, suffix []byte
}

func (c Compiler) plainScalar(ctx context.Context, file desiredstate.SourceFile, target desiredstate.ScalarReplacement, value string) (scalarSurroundings, bool) {
	data := file.Bytes()
	if len(target.Path) == 0 || value == "" || bytes.ContainsAny([]byte(value), "\r\n\u0085\u2028\u2029") ||
		bytes.HasPrefix(data, []byte("\xef\xbb\xbf")) || bytes.ContainsAny(data, "\u0085\u2028\u2029") ||
		bytes.Count(data, []byte("\r")) != bytes.Count(data, []byte("\r\n")) {
		return scalarSurroundings{}, false
	}
	docs, diagnostics, err := c.parser.Parse(ctx, []desiredstate.SourceFile{file})
	if err != nil || len(diagnostics) != 0 {
		return scalarSurroundings{}, false
	}
	at := slices.IndexFunc(docs, func(doc desiredstate.Document) bool { return doc.Index == target.Document })
	if at < 0 || docs[at].Root == nil || docs[at].Root.Kind != desiredstate.DocumentKind || len(docs[at].Root.Content) != 1 {
		return scalarSurroundings{}, false
	}
	node := docs[at].Root.Content[0]
	var key *desiredstate.Node
	for i, segment := range target.Path {
		if segment == desiredstate.NamedMemberSegment {
			node = plainNamedMember(node, target.Member)
			if node == nil || i != target.Member.PathIndex || i == len(target.Path)-1 {
				return scalarSurroundings{}, false
			}
			continue
		}
		key, node = plainMappingEntry(node, segment)
		if node == nil {
			return scalarSurroundings{}, false
		}
	}
	if !literalScalar(node) || node.Value != value || key.Line != node.Line {
		return scalarSurroundings{}, false
	}
	return splitScalar(data, node)
}

func plainNamedMember(node *desiredstate.Node, member desiredstate.NamedListMember) *desiredstate.Node {
	if member.Key == "" || member.Name == "" || !blockCollection(node, desiredstate.SequenceKind) {
		return nil
	}
	names := make(map[string]bool, len(node.Content))
	var selected *desiredstate.Node
	for _, item := range node.Content {
		_, name := plainMappingEntry(item, member.Key)
		if name == nil || !literalScalar(name) || name.Value == "" || names[name.Value] {
			return nil
		}
		names[name.Value] = true
		if name.Value == member.Name {
			selected = item
		}
	}
	return selected
}

func literalScalar(node *desiredstate.Node) bool {
	return node.Kind == desiredstate.ScalarKind && node.Style == desiredstate.PlainStyle &&
		node.Tag == "!!str" && !node.ExplicitTag && node.Anchor == ""
}

func plainMappingEntry(node *desiredstate.Node, segment string) (key, value *desiredstate.Node) {
	if !blockCollection(node, desiredstate.MappingKind) || len(node.Content)%2 != 0 {
		return nil, nil
	}
	for i := 0; i < len(node.Content); i += 2 {
		next := node.Content[i]
		if next.Value != segment {
			continue
		}
		if key != nil || !literalScalar(next) {
			return nil, nil
		}
		key, value = next, node.Content[i+1]
	}
	return key, value
}

func blockCollection(node *desiredstate.Node, kind desiredstate.Kind) bool {
	return node.Kind == kind && node.Style != desiredstate.FlowStyle && !node.ExplicitTag && node.Anchor == ""
}

func splitScalar(data []byte, node *desiredstate.Node) (scalarSurroundings, bool) {
	start := 0
	for line := 1; line < node.Line; line++ {
		end := bytes.IndexByte(data[start:], '\n')
		if end < 0 {
			return scalarSurroundings{}, false
		}
		start += end + 1
	}
	line, _, _ := bytes.Cut(data[start:], []byte("\n"))
	line = bytes.TrimSuffix(line, []byte("\r"))
	tail := line
	for column := 1; column < node.Column && len(tail) > 0; column++ {
		_, width := utf8.DecodeRune(tail)
		tail = tail[width:]
	}
	rest, found := bytes.CutPrefix(tail, []byte(node.Value))
	suffix := bytes.TrimLeft(rest, " \t")
	if !found || len(suffix) != 0 && (len(rest) == len(suffix) || suffix[0] != '#') {
		return scalarSurroundings{}, false
	}
	offset := start + len(line) - len(tail)
	return scalarSurroundings{prefix: data[:offset], suffix: data[offset+len(node.Value):]}, true
}
