package project

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/pelletier/go-toml/v2"
	"github.com/pelletier/go-toml/v2/unstable"
)

// The TOML parser locates grant declarations so edits preserve unrelated
// entries and owner comments. The caller validates the result again.
func updateGrantConfig(src []byte, index int, value grant) ([]byte, error) {
	parser := unstable.Parser{KeepComments: true}
	parser.Reset(src)
	var starts []int
	for parser.NextExpression() {
		node := parser.Expression()
		switch node.Kind {
		case unstable.ArrayTable, unstable.KeyValue:
		default:
			continue
		}
		keys := node.Key()
		if !keys.Next() || string(keys.Node().Data) != "grants" {
			continue
		}
		key := keys.Node()
		if keys.Next() {
			continue
		}
		if node.Kind == unstable.KeyValue {
			return editInlineGrants(src, key, node.Value(), index, value)
		}
		offset := int(key.Raw.Offset)
		starts = append(starts, bytes.LastIndexByte(src[:offset], '\n')+1)
	}
	if err := parser.Error(); err != nil {
		return nil, err
	}
	rendered, err := toml.Marshal(hostGrants{Grants: []grant{value}})
	if err != nil {
		return nil, err
	}
	if index < 0 {
		return bytes.Join([][]byte{src, []byte("\n"), rendered}, nil), nil
	}
	if index >= len(starts) {
		return nil, errors.New("could not locate reviewed grant in host config")
	}
	end := len(src)
	if index+1 < len(starts) {
		end = starts[index+1]
	}
	end = endOfGrant(src, starts[index], end)
	return bytes.Join([][]byte{src[:starts[index]], rendered, src[end:]}, nil), nil
}

func endOfGrant(src []byte, start, end int) int {
	for end > start {
		last := end
		if src[last-1] == '\n' {
			last--
		}
		begin := bytes.LastIndexByte(src[start:last], '\n') + 1 + start
		line := bytes.TrimSpace(src[begin:last])
		if len(line) > 0 && line[0] != '#' {
			break
		}
		end = begin
	}
	return end
}

func editInlineGrants(src []byte, key, list *unstable.Node, index int, value grant) ([]byte, error) {
	if list.Kind != unstable.Array {
		return nil, errors.New("could not locate inline grants array")
	}
	data, err := toml.Marshal(struct {
		Grant grant `toml:"grant,inline"`
	}{value})
	if err != nil {
		return nil, err
	}
	_, raw, ok := bytes.Cut(data, []byte("="))
	if !ok {
		return nil, errors.New("could not encode inline grant")
	}
	rendered := bytes.TrimSpace(raw)
	if index < 0 {
		start := int(key.Raw.Offset + key.Raw.Length)
		open := bytes.IndexByte(src[start:], '[')
		if open < 0 {
			return nil, errors.New("could not locate inline grants")
		}
		at := start + open + 1
		// Append after existing entries when possible, keeping their ordinal
		// positions and any inline host comments exactly as written.
		children := list.Children()
		for children.Next() {
			if node := children.Node(); node.Kind == unstable.InlineTable {
				end, err := inlineGrantEnd(src, node)
				if err != nil {
					return nil, err
				}
				at = end
			}
		}
		if at == start+open+1 {
			return bytes.Join([][]byte{src[:at], rendered, src[at:]}, nil), nil
		}
		return bytes.Join([][]byte{src[:at], []byte(", "), rendered, src[at:]}, nil), nil
	}
	children := list.Children()
	for children.Next() {
		node := children.Node()
		if node.Kind != unstable.InlineTable {
			continue
		}
		if index == 0 {
			end, err := inlineGrantEnd(src, node)
			if err != nil {
				return nil, err
			}
			return bytes.Join([][]byte{src[:node.Raw.Offset], rendered, src[end:]}, nil), nil
		}
		index--
	}
	return nil, errors.New("could not locate reviewed inline grant")
}

func inlineGrantEnd(src []byte, node *unstable.Node) (int, error) {
	// A grant's fields are scalar values or arrays of scalar methods.
	last := grantNodeEnd(node)
	end := bytes.IndexByte(src[last:], '}')
	if end < 0 {
		return 0, fmt.Errorf("could not find end of inline grant at byte %d", node.Raw.Offset)
	}
	return last + end + 1, nil
}

func grantNodeEnd(node *unstable.Node) int {
	end := int(node.Raw.Offset + node.Raw.Length)
	for c := node.Children(); c.Next(); {
		end = max(end, grantNodeEnd(c.Node()))
	}
	return end
}
