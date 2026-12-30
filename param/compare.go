// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

package param

import (
	"cmp"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
)

// Names of settings that aren't in the schemas under this name.
const (
	// NeedsOneOf is for a section that needs at least one of some parameters.
	NeedsOneOf = "needsOneOf"
	// Rules is for the other rules of a section, such as which parameters are needed
	// together.
	Rules = "rules"
	// Required is whether the section has to have the parameter. In a schema, it is a
	// list in the section.
	Required = "required"

	// SectionType is the type of a section, as a value of the setting "type".
	SectionType = "section"

	defaultKey        = "default"
	descriptionKey    = "description"
	dynamicKey        = "dynamic"
	enterpriseOnlyKey = "enterpriseOnly"
	enumKey           = "enum"
	itemsKey          = "items"
	minItemsKey       = "minItems"
	oneOfKey          = "oneOf"
	propertiesKey     = "properties"
)

// Change is a difference between two versions: a parameter or a section that was
// added, removed, or accepts something else.
type Change struct {
	Path string
	// Types are the types of its section that it changed in. It is empty if it isn't
	// in a typed section. If Path is a typed section, it's the types that changed.
	Types []string
	// Section is whether it is a section in the version that has it, or in the newer
	// one if both do.
	Section bool
	// Old and New are what each version accepts. One that doesn't have it is nil.
	Old, New map[string]any
	// Settings are what changed, if both versions have it.
	Settings []Setting
	// Within has the content of a section that was added or removed. It isn't listed
	// apart from the section, and has the section's types.
	Within []Change
}

// Setting is a change in what a parameter accepts. A value is nil if it isn't set.
type Setting struct {
	Name     string
	Old, New any
}

// Added returns whether only the newer version has it.
func (c *Change) Added() bool { return c.Old == nil }

// Removed returns whether only the older version has it.
func (c *Change) Removed() bool { return c.New == nil }

// TopSections returns the names of the sections that aren't in another one, sorted.
func (c *Catalog) TopSections() []string {
	var res []string

	for _, path := range slices.Sorted(maps.Keys(c.sections)) {
		if !strings.Contains(path, sep) {
			res = append(res, path)
		}
	}

	return res
}

// Compare returns the changes from an older version to a newer one, sorted by path.
func Compare(older, newer *Catalog) []Change {
	c := comparison{older: flatten(older.root), newer: flatten(newer.root)}

	keys := slices.Collect(maps.Keys(c.older))

	for key := range c.newer {
		if c.older[key] == nil {
			keys = append(keys, key)
		}
	}

	slices.SortFunc(keys, compareKeys)

	var res []Change

	for _, key := range keys {
		// It is in the change of its section.
		if key != (nodeKey{}) && !c.sectionInBoth(key) {
			continue
		}

		if change, ok := c.change(key); ok {
			res = append(res, change)
		}
	}

	return mergeTypes(res)
}

// nodeKey is a parameter or section, in a section of the given type. A typed section
// has a node for itself, and one for each type.
type nodeKey struct{ path, sectionType string }

func compareKeys(a, b nodeKey) int {
	return cmp.Or(strings.Compare(a.path, b.path), strings.Compare(a.sectionType, b.sectionType))
}

type node struct {
	parent  nodeKey
	section bool
	schema  map[string]any
}

type comparison struct{ older, newer map[nodeKey]*node }

// sectionInBoth returns whether both versions have the section that key is in.
func (c *comparison) sectionInBoth(key nodeKey) bool {
	n := cmp.Or(c.newer[key], c.older[key])
	older, newer := c.older[n.parent], c.newer[n.parent]

	return older != nil && newer != nil && older.section && newer.section
}

func (c *comparison) change(key nodeKey) (Change, bool) {
	older, newer := c.older[key], c.newer[key]

	res := Change{Path: key.path}
	if key.sectionType != "" {
		res.Types = []string{key.sectionType}
	}

	switch {
	case older == nil:
		res.Section, res.New, res.Within = newer.section, newer.schema, within(c.newer, key, false)
	case newer == nil:
		res.Section, res.Old, res.Within = older.section, older.schema, within(c.older, key, true)
	default:
		res.Section, res.Old, res.New = newer.section, older.schema, newer.schema
		res.Settings = changedSettings(older.schema, newer.schema)

		// A parameter that became a section.
		if newer.section && !older.section {
			res.Within = within(c.newer, key, false)
		}

		return res, len(res.Settings) > 0
	}

	return res, true
}

// within returns the content of a section that was added or removed.
func within(nodes map[nodeKey]*node, section nodeKey, removed bool) []Change {
	var keys []nodeKey

	for key, n := range nodes {
		if n.parent == section && key != section {
			keys = append(keys, key)
		}
	}

	slices.SortFunc(keys, compareKeys)

	res := make([]Change, 0, len(keys))

	for _, key := range keys {
		n := nodes[key]
		change := Change{Path: key.path, Section: n.section, New: n.schema, Within: within(nodes, key, removed)}
		if removed {
			change.Old, change.New = change.New, nil
		}

		// What is in a section of one type doesn't repeat the type.
		if key.sectionType != section.sectionType {
			change.Types = []string{key.sectionType}
		}

		res = append(res, change)
	}

	return mergeTypes(res)
}

// mergeTypes merges the changes that are the same in more than one type of a section.
// The changes are sorted by path.
func mergeTypes(changes []Change) []Change {
	var res []Change

	for i := range changes {
		same := len(res) - 1
		for same >= 0 && res[same].Path == changes[i].Path && !sameChange(&res[same], &changes[i]) {
			same--
		}

		if same < 0 || res[same].Path != changes[i].Path {
			res = append(res, changes[i])
			continue
		}

		res[same].Types = append(res[same].Types, changes[i].Types...)
	}

	return res
}

func sameChange(a, b *Change) bool {
	if a.Added() != b.Added() || a.Removed() != b.Removed() ||
		len(a.Types) == 0 || len(b.Types) == 0 {
		return false
	}

	switch {
	case a.Removed():
		return true
	case a.Added():
		return reflect.DeepEqual(a.New, b.New) && slices.EqualFunc(a.Within, b.Within, func(x, y Change) bool {
			return x.Path == y.Path && reflect.DeepEqual(x.New, y.New)
		})
	default:
		return reflect.DeepEqual(a.Settings, b.Settings)
	}
}

// flatten returns every parameter and section of a schema.
func flatten(root map[string]any) map[nodeKey]*node {
	res := map[nodeKey]*node{{}: {section: true, schema: sectionSettings(root, root, false)}}
	addNodes(res, root, nodeKey{})

	return res
}

// addNodes adds what is in a section.
func addNodes(res map[nodeKey]*node, section map[string]any, parent nodeKey) {
	properties, _ := section[propertiesKey].(map[string]any)
	required := texts(section[Required])

	for name, value := range properties {
		child, ok := value.(map[string]any)
		if !ok {
			continue
		}

		key := nodeKey{path: strings.TrimPrefix(parent.path+sep+name, sep), sectionType: parent.sectionType}
		isRequired := slices.Contains(required, name)
		variants := sectionVariants(child)
		items, _ := child[itemsKey].(map[string]any)

		switch {
		case items[propertiesKey] != nil:
			res[key] = &node{parent: parent, section: true, schema: sectionSettings(child, items, isRequired)}
			addNodes(res, items, key)
		case child[propertiesKey] != nil:
			res[key] = &node{parent: parent, section: true, schema: sectionSettings(child, child, isRequired)}
			addNodes(res, child, key)
		case len(variants) > 0:
			res[key] = &node{parent: parent, section: true, schema: sectionSettings(child, nil, isRequired)}
			for _, variant := range variants {
				variantKey := nodeKey{path: key.path, sectionType: typeOf(variant)}
				res[variantKey] = &node{parent: key, section: true, schema: sectionSettings(variant, variant, false)}
				addNodes(res, variant, variantKey)
			}
		case name == typeKey && parent.sectionType != "":
			// The type is part of the key.
		default:
			res[key] = &node{parent: parent, schema: parameterSettings(child, isRequired)}
		}
	}
}

func parameterSettings(schema map[string]any, required bool) map[string]any {
	res := maps.Clone(schema)
	if required {
		res[Required] = true
	}

	return res
}

// sectionSettings returns the settings of a section itself. The rules for what is in
// it are in body, which is the same as schema, or in it if there can be more than one
// such section.
func sectionSettings(schema, body map[string]any, required bool) map[string]any {
	res := map[string]any{typeKey: SectionType}
	if required {
		res[Required] = true
	}

	for _, name := range []string{enterpriseOnlyKey, minItemsKey} {
		if value, ok := schema[name]; ok {
			res[name] = value
		}
	}

	rules := map[string]any{}

	for name, value := range body {
		switch name {
		case "$schema", descriptionKey, enterpriseOnlyKey, minItemsKey, propertiesKey, Required, typeKey:
			// These are above, or in the settings of what is in the section.
		case "anyOf", oneOfKey:
			if text := alternatives(value); text != "" {
				res[NeedsOneOf] = text
				continue
			}

			rules[name] = value
		default:
			rules[name] = value
		}
	}

	if len(rules) > 0 {
		res[Rules] = rules
	}

	return res
}

// alternatives returns the parameters that a section needs one of, or "" if the rule
// is another one.
func alternatives(rule any) string {
	list, _ := rule.([]any)

	var res []string

	for _, item := range list {
		alternative, _ := item.(map[string]any)
		names := texts(alternative[Required])

		// Every section of a type has the type.
		names = slices.DeleteFunc(names, func(name string) bool { return name == typeKey })
		if len(alternative) != 1 || len(names) == 0 {
			return ""
		}

		slices.Sort(names)

		text := strings.Join(names, " and ")
		if len(names) > 1 {
			text = "(" + text + ")"
		}

		res = append(res, text)
	}

	// The order in the schema doesn't matter. The simplest comes first.
	slices.SortFunc(res, func(a, b string) int {
		return cmp.Or(cmp.Compare(strings.Count(a, " "), strings.Count(b, " ")), strings.Compare(a, b))
	})

	return strings.Join(res, " or ")
}

func texts(list any) []string {
	values, _ := list.([]any)

	var res []string

	for _, value := range values {
		if text, ok := value.(string); ok {
			res = append(res, text)
		}
	}

	return res
}

// changedSettings returns the settings that differ, the most important first.
func changedSettings(older, newer map[string]any) []Setting {
	names := slices.Collect(maps.Keys(older))

	for name := range newer {
		if _, ok := older[name]; !ok {
			names = append(names, name)
		}
	}

	order := []string{
		typeKey, defaultKey, "minimum", "maximum", "minLength", "maxLength", enumKey,
		Required, NeedsOneOf, Rules, dynamicKey, enterpriseOnlyKey,
	}
	rank := func(name string) int {
		if i := slices.Index(order, name); i >= 0 {
			return i
		}

		return len(order)
	}

	slices.SortFunc(names, func(a, b string) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), strings.Compare(a, b))
	})

	var res []Setting

	for _, name := range names {
		if !sameSetting(name, older, newer) {
			setting := Setting{Name: name, Old: older[name], New: newer[name]}
			if name == Required {
				setting.Old, setting.New = older[name] != nil, newer[name] != nil
			}

			res = append(res, setting)
		}
	}

	return res
}

func sameSetting(name string, older, newer map[string]any) bool {
	a, inOlder := older[name]
	b, inNewer := newer[name]

	switch name {
	case descriptionKey:
		return true
	case dynamicKey, enterpriseOnlyKey:
		// The schemas before 7.0.0 don't say what is for the Enterprise Edition only.
		return !inOlder || !inNewer || a == b
	case enumKey:
		return sameElements(a, b)
	default:
		return sameValue(a, b)
	}
}

func sameElements(a, b any) bool {
	listA, okA := a.([]any)
	listB, okB := b.([]any)

	if !okA || !okB {
		return sameValue(a, b)
	}

	sorted := func(list []any) []string {
		res := make([]string, 0, len(list))
		for _, value := range list {
			text, _ := json.Marshal(value) //nolint:errchkjson // It comes from JSON.
			res = append(res, string(text))
		}

		slices.Sort(res)

		return res
	}

	return slices.Equal(sorted(listA), sorted(listB))
}

// sameValue compares the values of a setting, which can be schemas themselves.
func sameValue(a, b any) bool {
	switch valueA := a.(type) {
	case map[string]any:
		valueB, ok := b.(map[string]any)
		return ok && len(changedSettings(valueA, valueB)) == 0
	case []any:
		valueB, ok := b.([]any)
		return ok && slices.EqualFunc(valueA, valueB, sameValue)
	default:
		return reflect.DeepEqual(a, b)
	}
}
