// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

package upgrade

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/aerospike/aerospike-management-lib/asconfig"

	"github.com/aerospike/asconfig/conf"
)

const (
	sep     = "."
	nameKey = "name"
	typeKey = "type"

	typeDevice = "device"
	typeMemory = "memory"
	typePMem   = "pmem"
	typeFlash  = "flash"

	namespaces    = "namespaces"
	storageEngine = "storage-engine"
)

// section is a section of a config.
type section struct {
	// path is the one in the schemas, such as namespaces.storage-engine.
	path string
	// shown is the path with the names of sections in braces, as 'diff files' has it.
	shown string
	// kind is the type, if it has one.
	kind   string
	values map[string]any
	parent *section
	// children has the sections in this one, by the name that they have in values.
	children map[string][]*section
}

// child returns the path of something in the section, as it is in the schemas and as it
// is shown.
func (s *section) child(name string) (string, string) {
	return strings.TrimPrefix(s.path+sep+name, sep), strings.TrimPrefix(s.shown+sep+name, sep)
}

// sizeText is a number as a conf file can have it, which YAML has as text.
var sizeText = regexp.MustCompile(`^([0-9]+)([KMGTP]?)$`)

// number returns a value that is a number or a size, such as 2M.
func (s *section) number(name string) (uint64, bool) {
	text, ok := s.values[name].(string)
	if !ok {
		return toNumber(s.values[name])
	}

	parts := sizeText.FindStringSubmatch(strings.ToUpper(strings.TrimSpace(text)))
	if parts == nil {
		return 0, false
	}

	const bitsPerUnit = 10

	number, err := strconv.ParseUint(parts[1], 10, 64)
	// 'Index' is 0 for no unit.
	shift := bitsPerUnit * strings.Index(" KMGTP", parts[2])

	return number << shift, err == nil && number<<shift>>shift == number
}

// texts returns a list of texts, or a text as a list of one.
func (s *section) texts(name string) []string {
	var res []string

	switch value := s.values[name].(type) {
	case string:
		res = append(res, value)
	case []any:
		for _, item := range value {
			if text, ok := item.(string); ok {
				res = append(res, text)
			}
		}
	}

	return res
}

func (s *section) isSet(name string) bool {
	switch value := s.values[name].(type) {
	case nil:
		return false
	case []any:
		return len(value) > 0
	case string:
		return value != ""
	default:
		return true
	}
}

// config is a config as the schemas see it.
type config struct {
	sections []*section
}

// readConfig returns the sections of a config, each after the one that it is in.
func readConfig(handler conf.ConfHandler) (*config, error) {
	text, err := json.Marshal(handler.ToMap())
	if err != nil {
		return nil, fmt.Errorf("failed to read the config: %w", err)
	}

	var root map[string]any

	// Some sizes are too large for a float64.
	decoder := json.NewDecoder(bytes.NewReader(text))
	decoder.UseNumber()

	if err = decoder.Decode(&root); err != nil {
		return nil, fmt.Errorf("failed to read the config: %w", err)
	}

	res := &config{}
	res.add(&section{values: root})

	return res, nil
}

func (c *config) add(s *section) {
	s.kind, _ = s.values[typeKey].(string)
	c.sections = append(c.sections, s)

	s.children = map[string][]*section{}

	for _, name := range slices.Sorted(maps.Keys(s.values)) {
		path, shown := s.child(name)

		add := func(values map[string]any, shown string) {
			child := &section{path: path, shown: shown, values: values, parent: s}
			s.children[name] = append(s.children[name], child)
			c.add(child)
		}

		switch value := s.values[name].(type) {
		case map[string]any:
			add(value, shown)
		case []any:
			for i, item := range value {
				values, ok := item.(map[string]any)
				if !ok {
					break
				}

				sectionName, _ := values[nameKey].(string)
				if sectionName == "" {
					sectionName = strconv.Itoa(i)
				}

				add(values, shown+".{"+sectionName+"}")
			}
		}
	}
}

// at returns the sections with the given path.
func (c *config) at(path string) []*section {
	var res []*section

	for _, s := range c.sections {
		if s.path == path {
			res = append(res, s)
		}
	}

	return res
}

// find returns the section with the given context of the validation, such as
// (root).namespaces.0.storage-engine, and the name of what is in it, if the context is
// that of a parameter.
func (c *config) find(context string) (*section, string) {
	current := c.sections[0]

	for part := range strings.SplitSeq(context, sep) {
		if part == "(root)" {
			continue
		}

		// The index of a section that there can be more than one of.
		if index, err := strconv.Atoi(part); err == nil && current.parent != nil {
			siblings := current.parent.children[current.path[strings.LastIndex(current.path, sep)+1:]]
			if index < len(siblings) {
				current = siblings[index]
				continue
			}
		}

		children := current.children[part]
		if len(children) == 0 {
			return current, part
		}

		current = children[0]
	}

	return current, ""
}

// storageOf returns the storage-engine section of a namespace, or an empty one, which is
// the default.
func storageOf(namespace *section) *section {
	if storage := namespace.children[storageEngine]; len(storage) > 0 {
		return storage[0]
	}

	path, shown := namespace.child(storageEngine)

	return &section{path: path, shown: shown, kind: typeMemory, values: map[string]any{}, parent: namespace}
}

// namespaceOf returns the namespace that s is or is in, or nil.
func namespaceOf(s *section) *section {
	for ; s != nil; s = s.parent {
		if s.path == namespaces {
			return s
		}
	}

	return nil
}

// inMemory returns whether the namespace that s is or is in has its data in memory.
func inMemory(s *section) bool {
	namespace := namespaceOf(s)
	if namespace == nil {
		return false
	}

	storage := storageOf(namespace)

	return storage.kind == typeMemory || storage.values["data-in-memory"] == true
}

// memoryOnly returns whether the namespace that s is or is in has no devices or files.
func memoryOnly(s *section) bool {
	namespace := namespaceOf(s)
	if namespace == nil {
		return false
	}

	storage := storageOf(namespace)

	return storage.kind == typeMemory && !storage.isSet("devices") && !storage.isSet("files")
}

// is returns whether the config has what a rule or a task is for.
func (c *config) is(when string) bool {
	switch when {
	case whenXDR:
		return len(c.at("xdr.dcs"))+len(c.at("xdr.datacenters")) > 0
	case whenPersistence:
		return slices.ContainsFunc(c.at(namespaces), func(s *section) bool {
			return storageOf(s).kind == typeDevice
		})
	case whenMemoryOnly:
		return slices.ContainsFunc(c.at(namespaces), memoryOnly)
	case whenGated:
		flash := func(s *section) bool { return s.kind == "flash" }
		rack := func(s *section) bool { _, ok := s.number("rack-id"); return ok }

		return c.is(whenXDR) || slices.ContainsFunc(c.at("namespaces.index-type"), flash) ||
			slices.ContainsFunc(c.at(namespaces), rack) ||
			slices.ContainsFunc(c.at("service"), func(s *section) bool { return s.isSet("vault-url") })
	default:
		return true
	}
}

func toNumber(value any) (uint64, bool) {
	number, ok := value.(json.Number)
	if !ok {
		return 0, false
	}

	res, err := strconv.ParseUint(number.String(), 10, 64)

	return res, err == nil
}

// singular returns the path as a conf file has it, if the config is from one.
func singular(path string, format asconfig.Format) string {
	if format != asconfig.AeroConfig {
		return path
	}

	i := strings.LastIndex(path, sep) + 1

	return path[:i] + asconfig.SingularOf(path[i:])
}
