// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

package param

import (
	"maps"
	"slices"
	"strings"

	"github.com/aerospike/aerospike-management-lib/asconfig"
)

// Place is where a name is in a config.
type Place struct {
	// Section is the path of the section.
	Section string
	// Type is that of a typed section, and "" for any other.
	Type string
	// InConf is whether it is in a conf file, where the names of lists are singular.
	InConf bool
}

// Hint says what may be wrong with a name that isn't allowed where it is: it
// belongs in another section, it was removed or isn't there yet, or it is
// misspelled. It returns "" if it doesn't know.
func (s *Schemas) Hint(c *Catalog, place Place, name string) string {
	section := place.Section
	path := strings.TrimPrefix(section+sep+name, sep)

	if c.has(path) {
		return hintForType(c.params[path], section, place.Type)
	}

	for _, other := range []string{asconfig.PluralOf(name), asconfig.SingularOf(name)} {
		if other != name && c.has(strings.TrimPrefix(section+sep+other, sep)) {
			return place.didYouMean([]string{other})
		}
	}

	// The names in a logging section are those of the modules that log.
	if section != logging {
		if sections := c.sectionsWith(name); len(sections) > 0 {
			return "belongs in " + orList(sections)
		}
	}

	if hint := s.history(c, func(other *Catalog) bool {
		if section == logging {
			return other.has(path)
		}

		return len(other.sectionsWith(name)) > 0
	}); hint != "" {
		return hint
	}

	return place.didYouMean(closest(name, c.namesIn(section)))
}

func (p Place) didYouMean(names []string) string {
	if p.InConf {
		for i := range names {
			names[i] = asconfig.SingularOf(names[i])
		}
	}

	return didYouMean(names)
}

// Explain says what may be wrong with a name or a path that isn't a parameter, when
// Hint doesn't know, or without a section.
func (s *Schemas) Explain(c *Catalog, name string) string {
	parts := StripNames(name)
	if len(parts) == 0 {
		return ""
	}

	if path := c.sectionPath(name); path != "" {
		return "it is a section: " + path
	}

	name = parts[len(parts)-1]

	if found := c.Find(name); len(found) > 0 {
		if !sameName(name, found[0].Name()) {
			return didYouMean([]string{found[0].Name()})
		}

		sections := make([]string, 0, len(found))
		for _, p := range found {
			sections = append(sections, p.Section())
		}

		// More than one name in a section can match.
		return "belongs in " + orList(slices.Compact(sections))
	}

	if hint := s.history(c, func(other *Catalog) bool { return len(other.Find(name)) > 0 }); hint != "" {
		return hint
	}

	names := map[string]bool{}
	for _, p := range c.params {
		names[p.Name()] = true
	}

	return didYouMean(closest(name, slices.Sorted(maps.Keys(names))))
}

// hintForType is for a parameter that is in the section, but only for other types.
func hintForType(p *Param, section, sectionType string) string {
	if p == nil || sectionType == "" {
		return ""
	}

	types := p.Types()
	if len(types) == 0 || slices.Contains(types, sectionType) {
		return ""
	}

	return "only for " + section[strings.LastIndex(section, sep)+1:] + " " + orList(types)
}

// history returns when what isn't in c was removed or added.
func (s *Schemas) history(c *Catalog, in func(*Catalog) bool) string {
	current := slices.Index(s.versions, c.Version)
	has := func(version string) bool {
		other, err := s.Catalog(version)
		return err == nil && in(other)
	}

	for i := current - 1; i >= 0; i-- {
		if has(s.versions[i]) {
			return "removed in " + s.versions[i+1]
		}
	}

	for _, version := range s.versions[current+1:] {
		if has(version) {
			return "added in " + version
		}
	}

	return ""
}

// sectionsWith returns the sections, other than logging, that have the name.
func (c *Catalog) sectionsWith(name string) []string {
	var res []string

	for _, path := range slices.Sorted(maps.Keys(c.params)) {
		if p := c.params[path]; p.Section() != logging && sameName(name, p.Name()) {
			res = append(res, p.Section())
		}
	}

	// More than one name in a section can match.
	res = slices.Compact(res)

	for _, path := range slices.Sorted(maps.Keys(c.sections)) {
		parent, base := "", path
		if i := strings.LastIndex(path, sep); i >= 0 {
			parent, base = path[:i], path[i+1:]
		}

		if !sameName(name, base) {
			continue
		}

		if parent == "" {
			parent = "the top level"
		}

		res = append(res, parent)
	}

	return res
}

// namesIn returns the names of what can be in the section.
func (c *Catalog) namesIn(section string) []string {
	var res []string

	add := func(path string) {
		name := path[strings.LastIndex(path, sep)+1:]
		if strings.TrimSuffix(strings.TrimSuffix(path, name), sep) == section {
			res = append(res, name)
		}
	}

	for path := range c.params {
		add(path)
	}

	for path := range c.sections {
		add(path)
	}

	slices.Sort(res)

	return res
}

func didYouMean(names []string) string {
	// With more, it is a guess.
	const maxNames = 2
	if len(names) == 0 || len(names) > maxNames {
		return ""
	}

	return "did you mean " + orList(names) + "?"
}

func orList(items []string) string {
	last := len(items) - 1
	if last == 0 {
		return items[0]
	}

	return strings.Join(items[:last], ", ") + " or " + items[last]
}

// closest returns the names that are the most like name, if any is close enough to
// be what was meant.
func closest(name string, names []string) []string {
	const lettersPerTypo, maxTypos = 4, 3

	name = strings.ToLower(name)
	best := min(max(1, len(name)/lettersPerTypo), maxTypos)

	var res []string

	for _, other := range names {
		typos := min(distance(name, other), distance(name, asconfig.SingularOf(other)))

		switch {
		case typos < best:
			best, res = typos, []string{other}
		case typos == best:
			res = append(res, other)
		}
	}

	return res
}

// distance returns how many letters have to be added, left out, replaced or swapped
// with the next one to make b from a.
func distance(a, b string) int {
	rows := make([][]int, len(a)+1)
	for i := range rows {
		rows[i] = make([]int, len(b)+1)
		rows[i][0] = i
	}

	for j := range rows[0] {
		rows[0][j] = j
	}

	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			replace := rows[i-1][j-1]
			if a[i-1] != b[j-1] {
				replace++
			}

			rows[i][j] = min(rows[i-1][j]+1, rows[i][j-1]+1, replace)

			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				rows[i][j] = min(rows[i][j], rows[i-2][j-2]+1)
			}
		}
	}

	return rows[len(a)][len(b)]
}
