// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

//go:build unit

package param

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func compareText(t *testing.T, older, newer string) []Change {
	t.Helper()

	read := func(text string) *Catalog {
		var root map[string]any
		require.NoError(t, json.Unmarshal([]byte(text), &root))

		return &Catalog{root: root}
	}

	return Compare(read(older), read(newer))
}

func section(rules, properties string) string {
	return `{"properties": {"a": {"type": "object", ` + rules + `"properties": {` + properties + `}}}}`
}

func TestCompareIgnoresKeywords(t *testing.T) {
	tests := []struct{ name, older, newer string }{
		{
			"enterpriseOnly that wasn't there",
			section(``, `"b": {}`),
			section(`"enterpriseOnly": true, `, `"b": {"enterpriseOnly": true}`),
		},
		{"description", section(``, `"b": {"description": "x"}`), section(`"description": "y", `, `"b": {}`)},
		{"order of allowed values", section(``, `"b": {"enum": ["x", "y"]}`), section(``, `"b": {"enum": ["y", "x"]}`)},
		{
			"order of alternatives",
			section(`"anyOf": [{"required": ["b"]}, {"required": ["c", "d"]}], `, ``),
			section(`"anyOf": [{"required": ["d", "c"]}, {"required": ["b"]}], `, ``),
		},
		{
			"in a type of a parameter", section(``, `"b": {"oneOf": [{"type": "string"}]}`),
			section(``, `"b": {"oneOf": [{"type": "string", "enterpriseOnly": true}]}`),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Empty(t, compareText(t, tt.older, tt.newer))
			assert.Empty(t, compareText(t, tt.newer, tt.older))
		})
	}
}

func TestCompareSettings(t *testing.T) {
	tests := []struct {
		name, older, newer, path string
		want                     []Setting
	}{
		{
			"values", section(``, `"b": {"type": "string", "default": "x", "dynamic": false}`),
			section(``, `"b": {"type": "boolean", "default": false, "dynamic": true}`), "a.b",
			[]Setting{{"type", "string", "boolean"}, {"default", "x", false}, {"dynamic", false, true}},
		},
		{
			"required", section(``, `"b": {}`), section(`"required": ["b"], `, `"b": {}`), "a.b",
			[]Setting{{Required, false, true}},
		},
		{
			"enterpriseOnly", section(`"enterpriseOnly": true, `, ``), section(`"enterpriseOnly": false, `, ``), "a",
			[]Setting{{"enterpriseOnly", true, false}},
		},
		{
			"alternatives", section(``, ``),
			section(`"anyOf": [{"required": ["d", "c"]}, {"required": ["b"]}], `, ``), "a",
			[]Setting{{NeedsOneOf, nil, "b or (c and d)"}},
		},
		{
			"other rules", section(``, ``), section(`"dependencies": {"b": ["c"]}, `, ``), "a",
			[]Setting{{Rules, nil, map[string]any{"dependencies": map[string]any{"b": []any{"c"}}}}},
		},
		{
			"alternatives that aren't only lists of parameters", section(``, ``),
			section(`"anyOf": [{"required": ["b"]}, {"not": {}}], `, ``), "a",
			[]Setting{{Rules, nil, map[string]any{"anyOf": []any{
				map[string]any{"required": []any{"b"}}, map[string]any{"not": map[string]any{}},
			}}}},
		},
		{
			"whole file", `{}`, `{"anyOf": [{"required": ["b"]}]}`, "", []Setting{{NeedsOneOf, nil, "b"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			changes := compareText(t, tt.older, tt.newer)
			require.Len(t, changes, 1)
			assert.Equal(t, tt.path, changes[0].Path)
			assert.Equal(t, tt.want, changes[0].Settings)
		})
	}
}

func TestCompareSectionThatBecameOne(t *testing.T) {
	changes := compareText(t, `{"properties": {"a": {"type": "string"}}}`, section(``, `"b": {}`))
	require.Len(t, changes, 1)
	assert.Equal(t, []Setting{{"type", "string", SectionType}}, changes[0].Settings)
	require.Len(t, changes[0].Within, 1)
	assert.Equal(t, "a.b", changes[0].Within[0].Path)
}

// parameters returns the paths of the parameters, with the type of their section.
func parameters(c *Catalog) []string {
	var res []string

	for _, p := range c.All() {
		types := p.Types()
		if len(types) == 0 {
			types = []string{""}
		}

		for _, sectionType := range types {
			res = append(res, p.Path+" "+sectionType)
		}
	}

	slices.Sort(res)

	return res
}

// listed returns the same for the parameters that were added or removed, also those
// in sections.
func listed(changes []Change, wanted func(*Change) bool, types ...string) []string {
	var res []string

	for _, change := range changes {
		in := change.Types
		if len(in) == 0 {
			in = types
		}

		if len(in) == 0 {
			in = []string{""}
		}

		if !change.Section && wanted(&change) {
			for _, sectionType := range in {
				res = append(res, change.Path+" "+sectionType)
			}
		}

		res = append(res, listed(change.Within, wanted, in...)...)
	}

	// The names of sections aren't parameters in a Catalog.
	res = slices.DeleteFunc(res, func(text string) bool { return strings.HasSuffix(text, ".name ") })
	slices.Sort(res)

	return res
}

// without returns what is only in a. Both are sorted.
func without(a, b []string) []string {
	var res []string

	for _, text := range a {
		if _, ok := slices.BinarySearch(b, text); !ok {
			res = append(res, text)
		}
	}

	return res
}

func changedPaths(changes []Change) []string {
	var res []string
	for _, change := range changes {
		res = append(res, change.Path)
	}

	return slices.Compact(res)
}

// TestCompareEveryVersion checks that no parameter is missing or listed twice, against
// the parameters that each version has.
func TestCompareEveryVersion(t *testing.T) {
	schemas, err := NewSchemas()
	require.NoError(t, err)

	versions := schemas.Versions()

	for i, older := range versions {
		for _, newer := range versions[i+1:] {
			before, errOlder := schemas.Catalog(older)
			require.NoError(t, errOlder)

			after, errNewer := schemas.Catalog(newer)
			require.NoError(t, errNewer)

			changes := Compare(before, after)
			pair := older + " to " + newer

			added, removed := without(
				parameters(after),
				parameters(before),
			), without(
				parameters(before),
				parameters(after),
			)
			// It became a section in 4.3.0, and is in the change of the section.
			removed = slices.DeleteFunc(removed, func(text string) bool { return text == "namespaces.index-type " })

			assert.Equal(t, added, listed(changes, (*Change).Added), pair)
			assert.Equal(t, removed, listed(changes, (*Change).Removed), pair)

			// The other way round, the same things change.
			assert.Equal(t, changedPaths(changes), changedPaths(Compare(after, before)), pair)

			for _, change := range changes {
				assert.NotContains(t, change.Path, "[", pair)
				assert.NotContains(t, []string{"enum", "enterpriseOnly", "required", "oneOf"},
					change.Path[strings.LastIndex(change.Path, sep)+1:], pair)
			}
		}
	}
}

func TestTopSections(t *testing.T) {
	schemas, err := NewSchemas()
	require.NoError(t, err)

	catalog, err := schemas.Catalog("8.2.1")
	require.NoError(t, err)
	assert.Equal(t, []string{"logging", "mod-lua", "namespaces", "network", "security", "service", "xdr"},
		catalog.TopSections())
}
