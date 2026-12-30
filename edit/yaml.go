// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

package edit

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/aerospike/asconfig/param"
)

const (
	nullTag = "!!null"
	nameKey = "name"

	// pair is a key and its value in the content of a mapping.
	pair = 2
)

// yamlSection is a mapping in a YAML file. key is nil for the whole file, and for a
// section in a list.
type yamlSection struct {
	key    *yaml.Node
	value  *yaml.Node
	isRoot bool
}

// yamlValue returns a value as it is in a YAML file, which has no units.
func yamlValue(t target, text string, parsed any, types map[string]bool) (value, error) {
	if types[typeInteger] || types[typeBoolean] {
		return value{text: fmt.Sprint(parsed), parsed: parsed}, nil
	}

	switch {
	case t.param.Name() == secretsAddressPort:
		text = fmt.Sprint(parsed)
	case !types[typeArray]: // If it can be a list, it is read as one.
		parsed = text
	}

	// With quotes, if it needs them.
	quoted, err := yaml.Marshal(text)
	if err != nil {
		return value{}, t.errorf("the value can't be written as YAML")
	}

	res := strings.TrimSuffix(string(quoted), "\n")
	if strings.Contains(res, "\n") {
		return value{}, t.errorf("the value can't be written as YAML in one line")
	}

	return value{text: res, parsed: parsed}, nil
}

// setInYAML changes the value of the setting, or adds a line for it.
func setInYAML(text *text, t target) error {
	var doc yaml.Node
	if err := yaml.Unmarshal(text.bytes(), &doc); err != nil {
		return t.errorf("%w", err)
	}

	if len(doc.Content) == 0 {
		return t.errorf("the file is empty")
	}

	section := yamlSection{value: doc.Content[0], isRoot: true}

	for i, st := range t.steps {
		next := section.child(st.section)

		if next.key != nil && st.kind == param.Named {
			next = yamlSection{value: next.item(st.name)}
		}

		if next.value == nil {
			return addYAMLSection(text, t, section, i)
		}

		section = next
		if !section.canEdit() {
			return t.errorf("%s isn't written in a way that asconfig can change", pathOf(t.steps[:i+1]))
		}
	}

	setting := section.child(t.param.Name())
	if setting.key == nil {
		// Such as feature-key-files, for feature-key-file.
		if list := t.param.Name() + "s"; section.child(list).key != nil {
			return t.errorf("the file has %s, so change it in an editor", list)
		}

		return addYAMLLines(text, t, section, []string{t.param.Name() + ": " + t.value.text})
	}

	return replaceYAMLValue(text, t, setting)
}

func (s yamlSection) child(name string) yamlSection {
	if s.value.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(s.value.Content); i += pair {
			if s.value.Content[i].Value == name {
				return yamlSection{key: s.value.Content[i], value: s.value.Content[i+1]}
			}
		}
	}

	return yamlSection{}
}

// item returns the section with the name in a list, or nil.
func (s yamlSection) item(name string) *yaml.Node {
	for _, item := range s.value.Content {
		if itemName := (yamlSection{value: item}).child(nameKey); itemName.key != nil && itemName.value.Value == name {
			return item
		}
	}

	return nil
}

// isEmpty returns whether the section is there without settings.
func (s yamlSection) isEmpty() bool {
	return s.value.Tag == nullTag || s.value.Kind == yaml.MappingNode && len(s.value.Content) == 0
}

// canEdit returns whether each setting of the section is in a line of its own.
func (s yamlSection) canEdit() bool {
	if s.value.Anchor != "" {
		return false
	}

	return s.isEmpty() || s.value.Kind == yaml.MappingNode && s.value.Style&yaml.FlowStyle == 0
}

// offset returns where a node starts in its line.
func offset(line string, node *yaml.Node) int {
	column := 1
	for i := range line {
		if column == node.Column {
			return i
		}

		column++
	}

	return len(line)
}

// valueEnd returns where the value that starts at line[start:] ends, or false if it
// isn't in one line, or isn't a plain value.
func valueEnd(line string, start int, node *yaml.Node) (int, bool) {
	const plainStyle = 0

	rest, end, ok := line[start:], 0, false

	if node.Style == plainStyle {
		end, ok = len(node.Value), strings.HasPrefix(rest, node.Value)
	}

	if node.Style == yaml.DoubleQuotedStyle {
		end, ok = doubleQuotedEnd(rest)
	}

	if node.Style == yaml.SingleQuotedStyle {
		end, ok = singleQuotedEnd(rest)
	}

	return start + end, ok
}

// doubleQuotedEnd returns where the value that text starts with ends.
func doubleQuotedEnd(text string) (int, bool) {
	for i := 1; i < len(text); i++ {
		switch text[i] {
		case '\\':
			i++
		case '"':
			return i + 1, true
		}
	}

	return 0, false
}

// singleQuotedEnd returns where the value that text starts with ends.
func singleQuotedEnd(text string) (int, bool) {
	for i := 1; i < len(text); i++ {
		if text[i] != '\'' {
			continue
		}

		// Two of them are one in the value.
		if !strings.HasPrefix(text[i:], "''") {
			return i + 1, true
		}

		i++
	}

	return 0, false
}

func replaceYAMLValue(text *text, t target, setting yamlSection) error {
	node := setting.value

	// A key without a value.
	if node.Tag == nullTag && node.Value == "" {
		at, ok := afterKey(text, setting.key)
		if !ok {
			return t.errorf("its line isn't written in a way that asconfig can change")
		}

		text.replace(setting.key.Line-1, at, at, " "+t.value.text)

		return nil
	}

	if node.Kind == yaml.ScalarNode && node.Anchor == "" {
		line := text.lines[node.Line-1]
		start := offset(line, node)

		if end, ok := valueEnd(line, start, node); ok {
			text.replace(node.Line-1, start, end, t.value.text)
			return nil
		}
	}

	return t.errorf("its value isn't written in a way that asconfig can change")
}

// afterKey returns where the ':' after a key ends.
func afterKey(text *text, key *yaml.Node) (int, bool) {
	line := text.lines[key.Line-1]

	end, ok := valueEnd(line, offset(line, key), key)
	if !ok {
		return 0, false
	}

	colon := strings.Index(line[end:], ":")

	return end + colon + 1, colon >= 0
}

// addYAMLSection adds the sections from t.steps[missing] on, with the setting.
func addYAMLSection(text *text, t target, parent yamlSection, missing int) error {
	if err := t.checkCanAdd(missing); err != nil {
		return err
	}

	var (
		lines  []string
		indent string
	)

	for _, st := range t.steps[missing:] {
		lines = append(lines, indent+st.section+":")
		indent += yamlIndent(text)
	}

	lines = append(lines, indent+t.param.Name()+": "+t.value.text)

	return addYAMLLines(text, t, parent, lines)
}

// addYAMLLines adds lines to a section: after its last setting that has a line of
// its own, or at its start. At the top level, they go to the end of the file.
func addYAMLLines(text *text, t target, section yamlSection, lines []string) error {
	at, indent := -1, ""

	switch {
	case section.isRoot:
		at = len(text.lines)
	case section.isEmpty():
		if section.key == nil {
			return t.errorf("its section isn't written in a way that asconfig can change")
		}

		if err := removeYAMLValue(text, t, section); err != nil {
			return err
		}

		at, indent = section.key.Line, strings.Repeat(" ", section.key.Column-1)+yamlIndent(text)
	default:
		indent = strings.Repeat(" ", section.value.Content[0].Column-1)

		for i := 0; i+1 < len(section.value.Content); i += pair {
			key, node := section.value.Content[i], section.value.Content[i+1]
			if _, ok := valueEnd(text.lines[node.Line-1], offset(text.lines[node.Line-1], node), node); ok &&
				node.Kind == yaml.ScalarNode && node.Line == key.Line {
				at = node.Line
			}
		}

		if at < 0 && section.key != nil {
			at = section.key.Line
		}
	}

	if at < 0 {
		return t.errorf("its section isn't written in a way that asconfig can change")
	}

	for i := range lines {
		lines[i] = indent + lines[i]
	}

	text.insert(at, lines...)

	return nil
}

// removeYAMLValue removes the {} or null of an empty section.
func removeYAMLValue(text *text, t target, section yamlSection) error {
	node := section.value
	if node.Tag == nullTag && node.Value == "" {
		return nil
	}

	line := text.lines[node.Line-1]
	start := offset(line, node)
	end := start + len(node.Value)

	if node.Kind == yaml.MappingNode {
		closing := strings.Index(line[start:], "}")
		if closing < 0 {
			return t.errorf("its section isn't written in a way that asconfig can change")
		}

		end = start + closing + 1
	}

	if node.Line != section.key.Line {
		return t.errorf("its section isn't written in a way that asconfig can change")
	}

	before := strings.TrimRight(line[:start], " ")
	text.replace(node.Line-1, len(before), end, "")

	return nil
}

// yamlIndent returns how much further the settings of a section are indented.
func yamlIndent(text *text) string {
	var doc yaml.Node
	if err := yaml.Unmarshal(text.bytes(), &doc); err != nil || len(doc.Content) == 0 {
		return defaultIndent
	}

	root := doc.Content[0]
	for i := 0; i+1 < len(root.Content); i += pair {
		key, node := root.Content[i], root.Content[i+1]
		if node.Kind == yaml.MappingNode && node.Style&yaml.FlowStyle == 0 && len(node.Content) > 0 {
			return strings.Repeat(" ", max(1, node.Content[0].Column-key.Column))
		}
	}

	return defaultIndent
}
