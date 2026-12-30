// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

//go:build unit

package upgrade

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/aerospike/asconfig/param"
)

func catalogs(t *testing.T) []*param.Catalog {
	t.Helper()

	schemas, err := param.NewSchemas()
	require.NoError(t, err)

	var res []*param.Catalog

	for _, version := range schemas.Versions() {
		catalog, errCatalog := schemas.Catalog(version)
		require.NoError(t, errCatalog)

		res = append(res, catalog)
	}

	return res
}

// TestEveryRemovedParameterHasRule fails if a new schema doesn't have a parameter any
// more, and rules.yaml has nothing about it.
func TestEveryRemovedParameterHasRule(t *testing.T) {
	r, err := loadRules()
	require.NoError(t, err)

	all := catalogs(t)
	for i, newer := range all[1:] {
		for _, change := range param.Compare(all[i], newer) {
			if !change.Removed() {
				continue
			}

			types := change.Types
			if len(types) == 0 {
				types = []string{""}
			}

			for _, sectionType := range types {
				assert.NotNil(t, r.removal(newer.Version, change.Path, sectionType, nil),
					"rules.yaml has nothing about %s %s, which %s removed", change.Path, sectionType, newer.Version)
			}
		}
	}
}

// TestRules checks each rule against the schemas.
func TestRules(t *testing.T) {
	r, err := loadRules()
	require.NoError(t, err)

	all := catalogs(t)

	for _, rule := range r.Removed {
		i := slices.IndexFunc(all, func(c *param.Catalog) bool { return c.Version == rule.Version })
		require.Positive(t, i, rule.Version)

		before, after := all[i-1], all[i]

		assert.Contains(t, []string{kindRename, kindMove, kindComputed, kindDecide, kindRemove}, rule.Kind, rule.Params)
		assert.Contains(t, []string{"", whenInMemory, whenMemoryOnly}, rule.When, rule.Params)
		assert.Equal(
			t,
			rule.Kind == kindRename || rule.Kind == kindMove || rule.Kind == kindComputed,
			rule.To != "",
			rule.Params,
		)
		assert.True(t, rule.Kind != kindDecide || rule.Text != "", "%v needs a text", rule.Params)
		assert.True(t, rule.To == "" || len(rule.Params) == 1, "%v can't have the same replacement", rule.Params)

		for _, path := range rule.Params {
			name := rule.Version + " " + path

			old := before.Param(path)
			if old == nil {
				_, isSection := before.SectionKind(path)
				assert.True(t, isSection, name+" isn't in the version before")

				continue
			}

			types := rule.Types
			if len(types) == 0 {
				types = old.Types()
			}

			if len(types) == 0 {
				types = []string{""}
			}

			for _, sectionType := range types {
				assert.True(t, before.Has(path, sectionType), name)
				assert.False(t, after.Has(path, sectionType), name)

				if rule.Kind == kindRename {
					assert.Equal(
						t,
						path[:strings.LastIndex(path, sep)],
						rule.To[:strings.LastIndex(rule.To, sep)],
						name,
					)
				}

				if rule.Kind != kindRename && rule.Kind != kindMove {
					continue
				}

				// The place of a moved parameter can have other types.
				newer := after.Schema(rule.To, sectionType)
				if rule.Kind == kindMove && newer == nil {
					newer = after.Schema(rule.To, typeDevice)
				}

				require.NotNil(t, newer, name+" to "+rule.To)
				assert.Equal(t, before.Schema(path, sectionType)["type"], newer["type"], name)
			}
		}
	}

	for _, d := range r.Deprecated {
		for _, path := range d.Params {
			i := slices.IndexFunc(all, func(c *param.Catalog) bool { return c.Version == d.Version })
			require.Positive(t, i, d.Version)
			assert.NotNil(t, all[i].Param(path), path)
		}
	}

	for _, d := range r.NewDefaults {
		i := slices.IndexFunc(all, func(c *param.Catalog) bool { return c.Version == d.Version })
		require.Positive(t, i, d.Version)

		for _, path := range d.Params {
			assert.NotNil(t, all[len(all)-1].Param(path), path)
		}
	}

	for _, s := range r.SameDefaults {
		assert.True(
			t,
			slices.ContainsFunc(all, func(c *param.Catalog) bool { return c.Param(s) != nil || c.IsSection(s) }),
			s,
		)
	}

	for _, task := range r.Tasks {
		assert.Contains(t, []string{"", whenGated, whenMemoryOnly, whenPersistence, whenXDR}, task.When, task.Text)
	}
}

// TestRenames checks that a renamed parameter has the same default, and accepts every
// value that it did.
func TestRenames(t *testing.T) {
	r, err := loadRules()
	require.NoError(t, err)

	all := catalogs(t)

	for _, rule := range r.Removed {
		if rule.Kind != kindRename {
			continue
		}

		i := slices.IndexFunc(all, func(c *param.Catalog) bool { return c.Version == rule.Version })
		types := all[i-1].Param(rule.Params[0]).Types()

		if len(types) == 0 {
			types = []string{""}
		}

		for _, sectionType := range types {
			name := rule.Params[0] + " " + sectionType
			before, after := all[i-1].Schema(rule.Params[0], sectionType), all[i].Schema(rule.To, sectionType)
			assert.Equal(t, fmt.Sprint(before["default"]), fmt.Sprint(after["default"]), name)

			leastBefore, _ := toNumber(before[minimum])
			leastAfter, _ := toNumber(after[minimum])
			mostBefore, _ := toNumber(before[maximum])
			mostAfter, _ := toNumber(after[maximum])

			assert.LessOrEqual(t, leastAfter, leastBefore, name)
			assert.GreaterOrEqual(t, mostAfter, mostBefore, name)
		}
	}
}
