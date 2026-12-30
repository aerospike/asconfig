// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

// Package param finds configuration parameters in the versioned config schemas:
// where a parameter belongs, what it accepts, and where its documentation is.
//
// A path is written as 'asconfig diff versions' prints it, without the names of
// sections: namespaces.storage-engine.flush-size.
package param

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	lib "github.com/aerospike/aerospike-management-lib"
	"github.com/aerospike/aerospike-management-lib/asconfig"

	"github.com/aerospike/asconfig/schema"
)

const (
	sep     = "."
	logging = "logging"
	nameKey = "name"
	typeKey = "type"
)

var (
	ErrUnsupportedVersion = errors.New("aerospike version unsupported")
	errInvalidSchema      = errors.New("invalid config schema")
)

// Kind is the kind of a section.
type Kind int

const (
	// Plain is a section such as service.
	Plain Kind = iota
	// Named is a section that can be there more than once, each with a name, such as
	// namespaces.
	Named
	// Typed is a section with a type, such as storage-engine.
	Typed
)

// Variant is what a parameter accepts in a section of the given types. Types is
// empty for a parameter that isn't in a typed section.
type Variant struct {
	Types  []string
	Schema map[string]any
}

// Param is a configuration parameter.
type Param struct {
	Path     string
	Variants []Variant
}

// Name returns the last part of the path.
func (p *Param) Name() string { return p.Path[strings.LastIndex(p.Path, sep)+1:] }

// Section returns the path without the name.
func (p *Param) Section() string {
	return strings.TrimSuffix(strings.TrimSuffix(p.Path, p.Name()), sep)
}

// Types returns the types of its section that have this parameter.
func (p *Param) Types() []string {
	var res []string
	for _, v := range p.Variants {
		res = append(res, v.Types...)
	}

	return res
}

// Catalog has the parameters and sections of one server version.
type Catalog struct {
	Version  string
	params   map[string]*Param
	sections map[string]Kind
	root     map[string]any
}

// Param returns the parameter at path, or nil.
func (c *Catalog) Param(path string) *Param { return c.params[path] }

// SectionKind returns the kind of the section at path, and whether there is one.
func (c *Catalog) SectionKind(path string) (Kind, bool) {
	kind, ok := c.sections[path]
	return kind, ok
}

// Has returns whether there is a parameter or a section at path. For a parameter of a
// typed section, sectionType is the type that has to have it.
func (c *Catalog) Has(path, sectionType string) bool {
	if c.params[path] != nil {
		return c.Schema(path, sectionType) != nil
	}

	_, isSection := c.sections[path]

	return isSection
}

// Schema returns what the parameter at path accepts in a section of the given type, or
// nil if it isn't there. The type doesn't matter if the section has none.
func (c *Catalog) Schema(path, sectionType string) map[string]any {
	p := c.params[path]
	if p == nil {
		return nil
	}

	for _, v := range p.Variants {
		if len(v.Types) == 0 || slices.Contains(v.Types, sectionType) {
			return v.Schema
		}
	}

	return nil
}

// All returns every parameter, sorted by path.
func (c *Catalog) All() []*Param {
	res := make([]*Param, 0, len(c.params))
	for _, path := range slices.Sorted(maps.Keys(c.params)) {
		res = append(res, c.params[path])
	}

	return res
}

// Find returns the parameters with the given name or path, sorted by path. Upper
// and lower case don't matter, nor whether a name is singular, as in a conf file,
// or plural, as in YAML. The names of sections, as in namespaces.{test}, are
// ignored.
func (c *Catalog) Find(name string) []*Param {
	parts := StripNames(strings.ToLower(name))

	var res []*Param

	for _, p := range c.All() {
		path := strings.Split(p.Path, sep)
		if len(parts) == 1 {
			path = path[len(path)-1:]
		}

		if slices.EqualFunc(parts, path, sameName) {
			res = append(res, p)
		}
	}

	return res
}

// StripNames splits a path into its parts, without the names of sections, which
// are in braces.
func StripNames(path string) []string {
	var res []string

	for path != "" {
		// The name can have a '}' in it.
		if strings.HasPrefix(path, "{") {
			_, path, _ = strings.Cut(path, "}"+sep)
			continue
		}

		var part string

		part, path, _ = strings.Cut(path, sep)
		res = append(res, part)
	}

	return res
}

func sameName(a, b string) bool {
	return a == b || asconfig.PluralOf(a) == b || asconfig.SingularOf(a) == b
}

// IsSection returns whether path is a section or, if it is only a name, whether a
// section has it.
func (c *Catalog) IsSection(path string) bool { return c.sectionPath(path) != "" }

// sectionPath returns the path of the section with the given path or name, or "".
func (c *Catalog) sectionPath(name string) string {
	parts := StripNames(strings.ToLower(name))

	// Such as service, and not network.service.
	if path := strings.Join(parts, sep); path != "" {
		if _, ok := c.sections[path]; ok {
			return path
		}
	}

	for _, path := range slices.Sorted(maps.Keys(c.sections)) {
		section := strings.Split(path, sep)
		if len(parts) == 1 {
			section = section[len(section)-1:]
		}

		if slices.EqualFunc(parts, section, sameName) {
			return path
		}
	}

	return ""
}

func (c *Catalog) has(path string) bool {
	_, isSection := c.sections[path]
	return isSection || c.params[path] != nil
}

// Schemas has the config schema of each version.
type Schemas struct {
	versions []string
	schemas  schema.SchemaMap
	catalogs map[string]*Catalog
}

// NewSchemas returns the schemas that are built into asconfig.
func NewSchemas() (*Schemas, error) {
	schemas, err := schema.NewSchemaMap()
	if err != nil {
		return nil, fmt.Errorf("failed to load schema map: %w", err)
	}

	versions := slices.Collect(maps.Keys(schemas))
	slices.SortFunc(versions, func(a, b string) int {
		cmp, errCompare := lib.CompareVersions(a, b)
		if errCompare != nil {
			return strings.Compare(a, b)
		}

		return cmp
	})

	return &Schemas{versions: versions, schemas: schemas, catalogs: map[string]*Catalog{}}, nil
}

// Versions returns the versions that have a schema, the oldest first.
func (s *Schemas) Versions() []string { return slices.Clone(s.versions) }

// Newest returns the newest version that has a schema.
func (s *Schemas) Newest() string { return s.versions[len(s.versions)-1] }

// Catalog returns the parameters of a version. A hotfix version, such as 7.1.0.27,
// has those of 7.1.0.
func (s *Schemas) Catalog(version string) (*Catalog, error) {
	base, err := asconfig.BaseVersion(version)
	if err != nil {
		return nil, err
	}

	if c, ok := s.catalogs[base]; ok {
		return c, nil
	}

	text, ok := s.schemas[base]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedVersion, base)
	}

	var root map[string]any

	// Some limits are too large for a float64.
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()

	if err = decoder.Decode(&root); err != nil {
		return nil, fmt.Errorf("%w: version %s: %w", errInvalidSchema, base, err)
	}

	c := &Catalog{Version: base, params: map[string]*Param{}, sections: map[string]Kind{}, root: root}
	c.addProperties(root, "", "")
	s.catalogs[base] = c

	return c, nil
}

// addProperties adds what is in the section at path, which has the given type if it
// is a typed one.
func (c *Catalog) addProperties(section map[string]any, path, sectionType string) {
	properties, _ := section["properties"].(map[string]any)

	for _, name := range slices.Sorted(maps.Keys(properties)) {
		child, ok := properties[name].(map[string]any)
		if !ok {
			continue
		}

		c.add(child, name, path, sectionType)
	}
}

func (c *Catalog) add(child map[string]any, name, section, sectionType string) {
	path := strings.TrimPrefix(section+sep+name, sep)

	if items, ok := child["items"].(map[string]any); ok && items["properties"] != nil {
		c.sections[path] = Named
		c.addProperties(items, path, "")

		return
	}

	if child["properties"] != nil {
		c.sections[path] = Plain
		c.addProperties(child, path, "")

		return
	}

	if variants := sectionVariants(child); len(variants) > 0 {
		c.sections[path] = Typed
		for _, variant := range variants {
			c.addProperties(variant, path, typeOf(variant))
		}

		return
	}

	// These are in the line that starts the section.
	if name == nameKey || name == typeKey && sectionType != "" {
		return
	}

	p := c.params[path]
	if p == nil {
		p = &Param{Path: path}
		c.params[path] = p
	}

	p.addVariant(child, sectionType)
}

func (p *Param) addVariant(schema map[string]any, sectionType string) {
	if sectionType == "" {
		p.Variants = append(p.Variants, Variant{Schema: schema})
		return
	}

	for i, v := range p.Variants {
		if sameSchema(v.Schema, schema) {
			p.Variants[i].Types = append(p.Variants[i].Types, sectionType)
			return
		}
	}

	p.Variants = append(p.Variants, Variant{Types: []string{sectionType}, Schema: schema})
}

func sameSchema(a, b map[string]any) bool {
	textA, errA := json.Marshal(a)
	textB, errB := json.Marshal(b)

	return errA == nil && errB == nil && string(textA) == string(textB)
}

func sectionVariants(node map[string]any) []map[string]any {
	var res []map[string]any

	oneOf, _ := node["oneOf"].([]any)
	for _, v := range oneOf {
		if variant, ok := v.(map[string]any); ok && variant["properties"] != nil {
			res = append(res, variant)
		}
	}

	return res
}

// typeOf returns the type that a variant of a typed section is for.
func typeOf(variant map[string]any) string {
	properties, _ := variant["properties"].(map[string]any)
	typeSchema, _ := properties[typeKey].(map[string]any)
	enum, _ := typeSchema["enum"].([]any)

	if len(enum) == 0 {
		return ""
	}

	res, _ := enum[0].(string)

	return res
}
