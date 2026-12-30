// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

package edit

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/aerospike/aerospike-management-lib/asconfig"

	"github.com/aerospike/asconfig/param"
)

const (
	typeInteger = "integer"
	typeBoolean = "boolean"
	typeArray   = "array"

	// secretsAddressPort has spaces in a conf file where YAML has colons.
	secretsAddressPort = "secrets-address-port"
)

var (
	errSettingSyntax = errors.New("--set needs <path>=<value>")
	errUnknown       = errors.New("unknown parameter")
	errWhichSection  = errors.New("say which one")
)

var (
	settingName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	// nameEnd is what ends the name of a section, which can have a '}' in it.
	nameEnd = regexp.MustCompile(`}[.=]`)
)

// wholeNumber can have a unit, as in 1M.
var wholeNumber = regexp.MustCompile(`^-?[0-9]+[A-Za-z]?$`)

// value is the new value of a parameter.
type value struct {
	text   string // as it is in the file
	parsed any    // as it is read from the file
}

// splitSetting splits <path>=<value>. The names of sections, in braces, can have a
// '.' or a '='.
func splitSetting(setting string) ([]string, string, error) {
	var (
		parts []string
		rest  = setting
	)

	for {
		var part string

		if strings.HasPrefix(rest, "{") {
			end := nameEnd.FindStringIndex(rest)
			if end == nil {
				return nil, "", errSettingSyntax
			}

			part, rest = rest[:end[0]+1], rest[end[0]+1:]
		} else {
			i := strings.IndexAny(rest, ".=")
			if i < 0 {
				return nil, "", errSettingSyntax
			}

			part, rest = rest[:i], rest[i:]
		}

		// The error leaves out the text, since a part of the value can be in it if the
		// '=' was mistyped.
		if part == "{}" || !isName(part) && !settingName.MatchString(part) || rest == "" {
			return nil, "", errSettingSyntax
		}

		parts = append(parts, part)

		switch rest[0] {
		case '=':
			if isName(part) {
				return nil, "", errSettingSyntax
			}

			return parts, rest[1:], nil
		case '.':
			rest = rest[1:]
		default:
			return nil, "", errSettingSyntax
		}
	}
}

func isName(part string) bool { return strings.HasPrefix(part, "{") }

// resolve finds the parameter that a setting is for.
func (e *Editor) resolve(setting string, conf asconfig.Conf, format asconfig.Format) (target, error) {
	parts, text, err := splitSetting(setting)
	if err != nil {
		return target{}, err
	}

	path := strings.Join(parts, ".")

	params := slices.DeleteFunc(e.catalog.Find(path), func(p *param.Param) bool {
		// 'Find' takes any case, and the server doesn't.
		return !hasNames(p, parts)
	})

	// Such as feature-key-file, which is also the singular of feature-key-files.
	isOther := func(p *param.Param) bool { return p.Name() != parts[len(parts)-1] }
	if exact := slices.DeleteFunc(slices.Clone(params), isOther); len(exact) > 0 {
		params = exact
	}

	// A name alone means a module that logs, such as query, only if it is nothing else.
	isLog := func(p *param.Param) bool { return p.Section() == loggingSection }
	if others := slices.DeleteFunc(slices.Clone(params), isLog); len(parts) == 1 &&
		(len(others) > 0 || e.catalog.IsSection(path)) {
		params = others
	}

	switch {
	case len(params) == 0:
		return target{}, e.unknown(parts, path)
	case len(params) > 1:
		return target{}, e.ambiguous(path, params, conf)
	}

	steps, ok := e.steps(params[0], parts)
	if !ok {
		return target{}, e.ambiguous(path, params, conf)
	}

	t := target{param: params[0], steps: steps}

	t.value, err = e.newValue(t, text, format)

	return t, err
}

// hasNames returns whether the path has the parameter's names as they are, or in
// the singular or plural.
func hasNames(p *param.Param, parts []string) bool {
	parts = slices.DeleteFunc(slices.Clone(parts), isName)
	path := strings.Split(p.Path, ".")

	// Only the parameter's name was given.
	path = path[len(path)-len(parts):]

	for i, part := range parts {
		if part != path[i] && part != asconfig.SingularOf(path[i]) {
			return false
		}
	}

	return true
}

// unknown returns the error for a path that no parameter has.
func (e *Editor) unknown(parts []string, path string) error {
	var hint string

	sections := slices.DeleteFunc(slices.Clone(parts), isName)
	name := sections[len(sections)-1]
	sections = sections[:len(sections)-1]

	for i := range sections {
		sections[i] = asconfig.PluralOf(sections[i])
	}

	if _, ok := e.catalog.SectionKind(strings.Join(sections, ".")); ok {
		hint = e.schemas.Hint(e.catalog, param.Place{Section: strings.Join(sections, ".")}, name)
	}

	if hint == "" {
		hint = e.schemas.Explain(e.catalog, path)
	}

	err := fmt.Errorf("%w %s: %w in version %s", ErrSetting, path, errUnknown, e.catalog.Version)
	if hint != "" {
		err = fmt.Errorf("%w: %s", err, hint)
	}

	return err
}

// ambiguous returns the error for a name that more than one parameter has, or a
// path that lacks the names of sections. It lists the paths in the file.
func (e *Editor) ambiguous(path string, params []*param.Param, conf asconfig.Conf) error {
	var paths []string
	for _, p := range params {
		paths = append(paths, e.pathsIn(conf, p)...)
	}

	return fmt.Errorf("%w %s: %w: %s", ErrSetting, path, errWhichSection, strings.Join(paths, ", "))
}

// steps returns the sections that lead to the parameter, or false if the path lacks
// the name of one or has a name where there is none.
func (e *Editor) steps(p *param.Param, parts []string) ([]step, bool) {
	var (
		res     []step
		path    string
		onlyOne = len(parts) == 1
	)

	parts = parts[:len(parts)-1]

	for section := range strings.SplitSeq(p.Section(), ".") {
		path = strings.TrimPrefix(path+"."+section, ".")
		kind, _ := e.catalog.SectionKind(path)
		s := step{section: section, kind: kind}

		if !onlyOne {
			parts = parts[1:]
		}

		if kind == param.Named {
			if len(parts) == 0 || !isName(parts[0]) {
				return nil, false
			}

			s.name = parts[0][1 : len(parts[0])-1]
			parts = parts[1:]
		}

		res = append(res, s)
	}

	return res, len(parts) == 0
}

// pathsIn returns the paths that the parameter can have in the file, with the names
// of its sections. For a named section that isn't there, the name is <name>.
func (e *Editor) pathsIn(conf asconfig.Conf, p *param.Param) []string {
	prefixes, schemaPath := []string{""}, ""

	for section := range strings.SplitSeq(p.Section(), ".") {
		schemaPath = strings.TrimPrefix(schemaPath+"."+section, ".")
		kind, _ := e.catalog.SectionKind(schemaPath)

		var next []string

		for _, prefix := range prefixes {
			path := prefix + section + "."
			if kind != param.Named {
				next = append(next, path)
				continue
			}

			for _, name := range namesIn(conf, path) {
				next = append(next, path+"{"+name+"}.")
			}
		}

		prefixes = next
	}

	for i := range prefixes {
		prefixes[i] += p.Name()
	}

	return prefixes
}

// namesIn returns the names of the sections at a path such as "namespaces.".
func namesIn(conf asconfig.Conf, path string) []string {
	names := map[string]bool{}

	for key := range conf {
		rest, ok := strings.CutPrefix(key, path+"{")
		if !ok {
			continue
		}

		if name, _, found := strings.Cut(rest, "}."); found {
			names[name] = true
		} else {
			names[strings.TrimSuffix(rest, "}")] = true
		}
	}

	if len(names) == 0 {
		return []string{"<name>"}
	}

	return slices.Sorted(maps.Keys(names))
}

// newValue checks the value, and returns it as it is in a file of the given format.
func (e *Editor) newValue(t target, text string, format asconfig.Format) (value, error) {
	if strings.TrimSpace(text) == "" {
		return value{}, t.errorf("the value is empty")
	}

	// In a conf file, a '#' starts a comment.
	if strings.TrimSpace(text) != text || strings.Contains(text, "#") || strings.ContainsFunc(text, unicode.IsControl) {
		return value{}, t.errorf("the value has a character that isn't allowed, or a space around it")
	}

	types := typesOf(t.param)
	if len(types) == 1 && types[typeArray] {
		return value{}, t.errorf("it can have more than one value, so change it in an editor")
	}

	parsed, err := e.parseValue(t, text)
	if err != nil {
		return value{}, err
	}

	switch {
	case types[typeInteger]:
		if !wholeNumber.MatchString(text) || !wholeNumber.MatchString(fmt.Sprint(parsed)) {
			return value{}, t.errorf("the value isn't a whole number")
		}
	case types[typeBoolean]:
		if text != "true" && text != "false" {
			return value{}, t.errorf("the value isn't true or false")
		}
	default:
		parsed = fmt.Sprint(parsed)
	}

	if format == asconfig.YAML {
		return yamlValue(t, text, parsed, types)
	}

	if t.param.Name() == secretsAddressPort {
		text = strings.ReplaceAll(text, ":", " ")
	}

	return value{text: text, parsed: parsed}, nil
}

// parseValue returns the value as it is read from a conf file, with units such as
// 1M turned into a number.
func (e *Editor) parseValue(t target, text string) (any, error) {
	if t.steps[0].section == loggingSection {
		return text, nil
	}

	// The reader goes by the name alone, and not by the section.
	const section = "service"

	name := t.param.Name()

	conf, err := e.parse([]byte(section+" {\n"+asconfig.SingularOf(name)+" "+text+"\n}\n"), asconfig.AeroConfig)
	if err != nil {
		return nil, t.errorf("the value can't be read")
	}

	res, ok := conf[section+"."+name]
	if !ok {
		return nil, t.errorf("the value can't be read")
	}

	return res, nil
}

// typesOf returns the types that the parameter's value can have.
func typesOf(p *param.Param) map[string]bool {
	res := map[string]bool{}

	add := func(schema map[string]any) {
		if name, ok := schema["type"].(string); ok {
			res[name] = true
		}
	}

	for _, v := range p.Variants {
		add(v.Schema)

		alternatives, _ := v.Schema["oneOf"].([]any)
		for _, a := range alternatives {
			if schema, ok := a.(map[string]any); ok {
				add(schema)
			}
		}
	}

	return res
}
