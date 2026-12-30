// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

package edit

import (
	"slices"
	"strings"
	"unicode"

	"github.com/aerospike/aerospike-management-lib/asconfig"

	"github.com/aerospike/asconfig/param"
)

const (
	loggingSection = "logging"
	contextSetting = "context"
)

// notLogContexts are the names in a logging section that aren't those of a context.
var notLogContexts = []string{"facility", "path", "tag"}

// word is a part of a line.
type word struct {
	text       string
	start, end int
}

// confSetting is a line with a setting, which has at least one word.
type confSetting struct {
	line  int
	words []word
}

// confSection is a section of a conf file. The file has been read before, so its
// lines are known to be as expected.
type confSection struct {
	section  string // as in the schemas, such as namespaces
	name     string // of a named section
	first    int    // the line that starts it, or -1 for the whole file
	last     int    // the line that ends it
	settings []confSetting
	children []*confSection
}

func splitWords(line string) []word {
	line, _, _ = strings.Cut(line, "#")

	var res []word

	start := -1

	for i, r := range line {
		isSpace := unicode.IsSpace(r) || unicode.Is(unicode.Zs, r)

		switch {
		case isSpace && start >= 0:
			res = append(res, word{line[start:i], start, i})
			start = -1
		case !isSpace && start < 0:
			start = i
		}
	}

	if start >= 0 {
		res = append(res, word{line[start:], start, len(line)})
	}

	return res
}

func parseConf(lines []string) *confSection {
	root := &confSection{first: -1, last: len(lines)}
	open := []*confSection{root}

	for i, line := range lines {
		words := splitWords(line)
		if len(words) == 0 {
			continue
		}

		current := open[len(open)-1]

		switch {
		case words[0].text == "}" && len(open) > 1:
			current.last = i
			open = open[:len(open)-1]
		case words[len(words)-1].text == "{":
			child := newConfSection(current, words[:len(words)-1])
			child.first = i
			current.children = append(current.children, child)
			open = append(open, child)
		default:
			current.settings = append(current.settings, confSetting{line: i, words: words})
		}
	}

	return root
}

func newConfSection(parent *confSection, words []word) *confSection {
	if len(words) == 0 {
		return &confSection{}
	}

	res := &confSection{section: asconfig.PluralOf(words[0].text)}
	if len(words) > 1 {
		res.name = words[1].text
	}

	// Such as "console {" and "file /var/log/aerospike.log {".
	if parent.section == loggingSection {
		res.section, res.name = "", words[len(words)-1].text
	}

	return res
}

// find returns the sections that a step leads to.
func (s *confSection) find(st step) []*confSection {
	var res []*confSection

	for _, child := range s.children {
		if child.section != st.section {
			continue
		}

		switch {
		case st.section == loggingSection:
			for _, log := range child.children {
				if log.name == st.name {
					res = append(res, log)
				}
			}
		case st.kind != param.Named || child.name == st.name:
			res = append(res, child)
		}
	}

	return res
}

// setInConf changes the line of the setting, or adds one.
func setInConf(text *text, t target) error {
	root := parseConf(text.lines)

	// A section such as service can be there more than once.
	sections := []*confSection{root}
	for i, st := range t.steps {
		var next []*confSection
		for _, s := range sections {
			next = append(next, s.find(st)...)
		}

		if len(next) == 0 {
			return addConfSection(text, t, sections[0], i)
		}

		sections = next
	}

	var found []confSetting

	for _, s := range sections {
		for _, setting := range s.settings {
			if setting.is(t.confName()) {
				found = append(found, setting)
			}
		}
	}

	switch len(found) {
	case 0:
		addConfSetting(text, t, sections[0])
	case 1:
		found[0].replaceValue(text, len(t.confName()), t.value.text)
	default:
		return t.errorf("it is in the file more than once, so change it in an editor")
	}

	return nil
}

// confName returns the words that a line with the setting starts with.
func (t target) confName() []string {
	name := asconfig.SingularOf(t.param.Name())
	if t.steps[0].section == loggingSection && !slices.Contains(notLogContexts, name) {
		return []string{contextSetting, name}
	}

	return []string{name}
}

func (s confSetting) is(name []string) bool {
	if len(s.words) < len(name) {
		return false
	}

	for i, text := range name {
		if s.words[i].text != text {
			return false
		}
	}

	return true
}

// replaceValue replaces what follows the setting's name, up to a comment.
func (s confSetting) replaceValue(text *text, nameWords int, value string) {
	last := s.words[len(s.words)-1].end

	// Some can be there without a value, which means true.
	if len(s.words) == nameWords {
		text.replace(s.line, last, last, " "+value)
		return
	}

	text.replace(s.line, s.words[nameWords].start, last, value)
}

// addConfSetting adds a line after the section's last setting, or as its first line.
func addConfSetting(text *text, t target, s *confSection) {
	at, indent, space := s.first+1, indentOf(text.lines[s.first])+confIndent(text.lines), " "

	if len(s.settings) > 0 {
		last := s.settings[len(s.settings)-1]
		at, indent, space = last.line+1, indentOf(text.lines[last.line]), confSpace(text.lines, s.settings)
	}

	text.insert(at, indent+strings.Join(t.confName(), " ")+space+t.value.text)
}

// confSpace returns what is between the names and the values of the settings, if it
// is the same for all of them, as in the files that asconfig writes.
func confSpace(lines []string, settings []confSetting) string {
	const words = 2

	var res string

	for _, s := range settings {
		if len(s.words) != words || s.words[0].text == contextSetting {
			continue
		}

		space := lines[s.line][s.words[0].end:s.words[1].start]
		if res != "" && space != res {
			return " "
		}

		res = space
	}

	if res == "" {
		return " "
	}

	return res
}

// confIndent returns how much further the lines in a section are indented.
func confIndent(lines []string) string {
	if res := parseConf(lines).indentInside(lines); res != "" {
		return res
	}

	return defaultIndent
}

// indentInside returns how much further the first line that is indented more than
// its section is, or "".
func (s *confSection) indentInside(lines []string) string {
	var inside []int
	for _, setting := range s.settings {
		inside = append(inside, setting.line)
	}

	for _, child := range s.children {
		inside = append(inside, child.first)
	}

	for _, line := range inside {
		if s.first < 0 {
			break
		}

		if res, ok := strings.CutPrefix(indentOf(lines[line]), indentOf(lines[s.first])); ok && res != "" {
			return res
		}
	}

	for _, child := range s.children {
		if res := child.indentInside(lines); res != "" {
			return res
		}
	}

	return ""
}

// addConfSection adds the sections from t.steps[missing] on, with the setting, at the
// end of the section that they belong in.
func addConfSection(text *text, t target, parent *confSection, missing int) error {
	if err := t.checkCanAdd(missing); err != nil {
		return err
	}

	unit := confIndent(text.lines)
	indent, at := "", len(text.lines)

	if parent.first >= 0 {
		indent, at = indentOf(text.lines[parent.first])+unit, parent.last
	}

	var lines, ends []string

	if at > 0 && strings.TrimSpace(text.lines[at-1]) != "" {
		lines = append(lines, "")
	}

	for _, st := range t.steps[missing:] {
		lines = append(lines, indent+asconfig.SingularOf(st.section)+" {")
		ends = append([]string{indent + "}"}, ends...)
		indent += unit
	}

	lines = append(lines, indent+strings.Join(t.confName(), " ")+" "+t.value.text)
	text.insert(at, append(lines, ends...)...)

	return nil
}

// checkCanAdd returns an error if a section from t.steps[missing] on can't be added,
// since it takes more than the setting.
func (t target) checkCanAdd(missing int) error {
	for i, st := range t.steps[missing:] {
		switch path := pathOf(t.steps[:missing+i+1]); st.kind {
		case param.Plain:
		case param.Named:
			return t.errorf("%s isn't in the file", path)
		case param.Typed:
			return t.errorf("the file has no section for %s, which needs a type", path)
		}
	}

	return nil
}
