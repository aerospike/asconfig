// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

package upgrade

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/aerospike/aerospike-management-lib/asconfig"
	"github.com/go-logr/logr"

	"github.com/aerospike/asconfig/conf"
	"github.com/aerospike/asconfig/param"
)

const (
	errNotAllowed = "additional_property_not_allowed"
	errRequired   = "required"
	errTooLow     = "number_gte"
	errTooHigh    = "number_lte"
	errWrongType  = "invalid_type"

	minimum = "minimum"
	maximum = "maximum"

	mebibyte = 1 << 20

	writeBlockSize = "write-block-size"
	postWriteQueue = "post-write-queue"

	defaultWriteBlockSize = 1 * mebibyte
	largestRecord         = 8 * mebibyte
	writeBlock            = 8 * mebibyte // From 7.1.0 on.
	defaultPostWriteQueue = 256
	defaultPostWriteCache = 256 * mebibyte
	defaultFlushSize      = 1 * mebibyte
	smallestFlushSize     = 4 << 10
)

var errValidation = errors.New("failed to validate the config")

// validationErrors returns what a version doesn't accept.
func validationErrors(log logr.Logger, handler conf.ConfHandler, version string) ([]*asconfig.ValidationErr, error) {
	valid, res, err := handler.IsValid(log, version)
	if !valid && len(res) == 0 {
		return nil, fmt.Errorf("%w for version %s: %w", errValidation, version, err)
	}

	// An error about alternatives comes with one that says what is missing.
	isAboutAlternatives := func(e *asconfig.ValidationErr) bool {
		return e.ErrType == "number_one_of" || e.ErrType == "number_any_of" || e.ErrType == "number_all_of"
	}

	return slices.DeleteFunc(res, func(e *asconfig.ValidationErr) bool {
		return isAboutAlternatives(e) && slices.ContainsFunc(res, func(other *asconfig.ValidationErr) bool {
			return other != nil && !isAboutAlternatives(other) && strings.HasPrefix(other.Context, e.Context)
		})
	}), nil
}

// addRefused adds what the schema of the newer version doesn't accept.
func (r *reporter) addRefused(log logr.Logger, handler conf.ConfHandler) error {
	current, err := validationErrors(log, handler, r.from.Version)
	if err != nil {
		return err
	}

	newer, err := validationErrors(log, handler, r.to.Version)
	if err != nil {
		return err
	}

	for _, e := range newer {
		s, name := r.config.find(e.Context)

		item := r.refused(e, s, name)
		if item == nil {
			continue
		}

		if slices.ContainsFunc(current, func(other *asconfig.ValidationErr) bool {
			return other.Context == e.Context && other.ErrType == e.ErrType && other.Description == e.Description
		}) {
			item.Text = append(item.Text, "asconfig doesn't accept this for "+r.from.Version+" either.")
		}

		r.addTo(&r.report.Refused, *item)
	}

	return nil
}

// addTo adds an item, or its text to one that there is for the same path.
func (r *reporter) addTo(items *[]Item, item Item) {
	for i, other := range *items {
		if other.Path != item.Path {
			continue
		}

		for _, line := range item.Text {
			if !slices.Contains(other.Text, line) {
				(*items)[i].Text = append((*items)[i].Text, line)
			}
		}

		if other.Link == "" {
			(*items)[i].Link = item.Link
		}

		return
	}

	*items = append(*items, item)
}

func (r *reporter) refused(e *asconfig.ValidationErr, s *section, name string) *Item {
	switch e.ErrType {
	case errNotAllowed:
		notAllowed, _ := strings.CutPrefix(e.Description, "Additional property ")
		notAllowed, _ = strings.CutSuffix(notAllowed, " is not allowed")

		return r.notAllowed(s, notAllowed)
	case errRequired:
		missing, _ := strings.CutSuffix(e.Description, " is required")
		return r.missing(s, missing)
	}

	if name == "" {
		return &Item{Path: s.shown, Text: []string{e.Description + "."}}
	}

	return r.badValue(e, s, name)
}

// notAllowed returns the item for a parameter or section that the newer version doesn't
// have there.
func (r *reporter) notAllowed(s *section, name string) *Item {
	path, shown := s.child(name)

	// A conf file has the name of a list as a singular, and the library that reads it
	// doesn't know all of them.
	for _, other := range []string{asconfig.PluralOf(name), name + "s"} {
		if otherPath, _ := s.child(other); !r.from.Has(path, s.kind) && r.removedIn(otherPath, s.kind) != "" {
			path = otherPath
		}
	}

	item := &Item{Path: singular(shown, r.format), Value: value(r.from.Schema(path, s.kind), path, s.values[name])}

	version := r.removedIn(path, s.kind)
	if version == "" {
		text := "Version " + r.report.To + " doesn't have it, and neither does " + r.report.From + "."
		if r.from.Has(path, s.kind) {
			text = "Version " + r.report.To + " doesn't have it."
		}

		place := param.Place{Section: s.path, Type: s.kind, InConf: r.format == asconfig.AeroConfig}
		if hint := r.schemas.Hint(r.to, place, name); hint != "" {
			text += " Hint: " + hint + "."
		}

		item.Text = []string{text}

		return item
	}

	rule := r.rules.removal(version, path, s.kind, s)
	if rule == nil {
		item.Text = []string{"Removed in " + version + ". asconfig doesn't know of a replacement."}
		return item
	}

	item.Text, item.Link = r.applyRule(rule, s, name), url(rule.Link)

	return item
}

// applyRule returns what to do about a removed parameter.
func (r *reporter) applyRule(rule *removal, s *section, name string) []string {
	var (
		removed = "Removed in " + rule.Version + ". "
		current = s.values[name]
		text    string
	)

	if rule.Text != "" {
		text = " " + rule.Text
	}

	// A whole section has no value.
	if rule.Off != nil && current != nil && fmt.Sprint(current) == fmt.Sprint(rule.Off) {
		return []string{fmt.Sprintf("%sRemove it: with %v, it isn't used.", removed, rule.Off)}
	}

	switch rule.Kind {
	case kindRename, kindMove:
		return r.replace(rule, s, current)
	case kindComputed:
		return []string{removed + r.computed(rule, s) + text}
	case kindDecide:
		lines := []string{strings.TrimSpace(removed + "Decide:" + text)}
		return append(lines, r.facts(rule, s)...)
	default:
		return []string{removed + "Remove it." + text}
	}
}

// replace returns what to do about a parameter that has another name or place.
func (r *reporter) replace(rule *removal, s *section, current any) []string {
	path, sectionType := rule.To, s.kind
	place := ""

	if rule.Kind == kindMove {
		place = " in " + r.targetSection(rule.To, s)

		if strings.HasPrefix(rule.To, namespaces+sep+storageEngine) {
			sectionType = r.newStorageType(s)
		}
	}

	text := "Removed in " + rule.Version + ". Rename it to " + r.shownName(path) + "."
	if rule.Kind == kindMove {
		text = "Removed in " + rule.Version + ". Use " + r.shownName(path) + place + " instead, with the same value."
	}

	lines := []string{text}

	// The replacement can be gone too.
	if version := r.removedIn(path, sectionType); version != "" {
		if next := r.rules.removal(version, path, sectionType, s); next != nil && next.To != "" {
			lines = append(lines, "That one was removed in "+version+", for "+r.shownName(next.To)+".")
		} else {
			lines = append(lines, "That one was removed in "+version+".")
		}

		return lines
	}

	if target := r.targetOf(rule, s); target != nil {
		if _, isSet := target.values[path[strings.LastIndex(path, sep)+1:]]; isSet {
			lines = append(lines, "The file has "+r.shownName(path)+" already, so only one of them can stay.")
		}
	}

	return append(lines, r.limits(path, sectionType, current)...)
}

// targetOf returns the section that has the replacement, if it is in the file.
func (r *reporter) targetOf(rule *removal, s *section) *section {
	if rule.Kind == kindRename {
		return s
	}

	parent := rule.To[:strings.LastIndex(rule.To, sep)]
	for _, other := range r.config.at(parent) {
		if other.parent == s || s.parent == other {
			return other
		}
	}

	return nil
}

// targetSection returns the section of a path, as it is shown for the namespace or
// section that s is in.
func (r *reporter) targetSection(path string, s *section) string {
	parent := path[:strings.LastIndex(path, sep)]

	if rest, ok := strings.CutPrefix(parent, s.path+sep); ok {
		return s.shown + sep + rest
	}

	return parent
}

// limits returns what is wrong with a value for the parameter at path, in the newer
// version.
func (r *reporter) limits(path, sectionType string, current any) []string {
	number, ok := toNumber(current)
	if !ok {
		return nil
	}

	schema := r.to.Schema(path, sectionType)
	if least, hasLeast := toNumber(schema[minimum]); hasLeast && number < least {
		return []string{"The least for " + r.shownName(path) + " is " + size(path, least) + "."}
	}

	if most, hasMost := toNumber(schema[maximum]); hasMost && number > most {
		return []string{"The most for " + r.shownName(path) + " is " + size(path, most) + "."}
	}

	return nil
}

// newStorageType returns the type of the storage-engine section that the namespace of s
// needs in the newer version.
func (r *reporter) newStorageType(s *section) string {
	if inMemory(s) {
		return typeMemory
	}

	return storageOf(namespaceOf(s)).kind
}

// computed returns what to do about a parameter whose value has to be another one.
func (r *reporter) computed(rule *removal, s *section) string {
	isBlockSize := rule.Params[0] == namespaces+sep+storageEngine+sep+writeBlockSize

	if _, ok := s.number(r.nameOf(rule.Params[0])); !ok {
		return "asconfig can't read its value. See the guide for " + r.shownName(rule.To) + "."
	}

	switch {
	case isBlockSize && inMemory(s):
		return r.memoryBlockSize(s)
	case isBlockSize:
		return flushSize(writeBlockSizeOf(s), "Remove it, and set ")
	case inMemory(s):
		return "Remove it. A namespace in memory has no such cache."
	default:
		queue, _ := s.number(postWriteQueue)
		blocks := fmt.Sprintf("%d blocks of %s", queue, size(writeBlockSize, writeBlockSizeOf(s)))

		cache := postWriteCache(queue * writeBlockSizeOf(s))
		if cache == defaultPostWriteCache {
			return "Remove it: post-write-cache is 256M by default, which is as much as " + blocks + "."
		}

		return fmt.Sprintf("Set post-write-cache to %s instead, for %s. It is for each device, in whole blocks of 8M.",
			size(rule.To, cache), blocks)
	}
}

// postWriteCache returns the size of the cache in the blocks that the server has from
// 7.1.0 on. The server leaves out a part of a block.
func postWriteCache(bytes uint64) uint64 { return (bytes + writeBlock - 1) / writeBlock * writeBlock }

// flushSize returns how to keep writing in units of a size.
func flushSize(blockSize uint64, set string) string {
	const path = "flush-size"

	switch {
	case blockSize == defaultFlushSize:
		return "Remove it, and the server writes in units of the same size: flush-size is 1M by default."
	case blockSize < smallestFlushSize:
		return set + "flush-size in storage-engine to 4K, which is the least that it can be."
	default:
		return set + "flush-size in storage-engine to " + size(
			path,
			blockSize,
		) + ", to write in units of the same size. " +
			"It can be less, for a load that writes little."
	}
}

// memoryBlockSize returns what to do about write-block-size in a namespace in memory
// that has devices or files.
func (r *reporter) memoryBlockSize(s *section) string {
	namespace, blockSize := namespaceOf(s), writeBlockSizeOf(s)

	text := "Remove it."
	if limit, ok := namespace.number(maxRecordSize); !ok || limit == 0 {
		text += fmt.Sprintf(" Set %s in %s to %s, which was the most for a record.",
			maxRecordSize, namespace.shown, size(maxRecordSize, blockSize))
	}

	if blockSize != defaultFlushSize {
		text += " " + flushSize(blockSize, "Set ")
	}

	return text
}

// writeBlockSizeOf returns the size of the write blocks of a storage-engine section.
func writeBlockSizeOf(storage *section) uint64 {
	if blockSize, ok := storage.number(writeBlockSize); ok {
		return blockSize
	}

	return defaultWriteBlockSize
}

// facts returns what is in the file that matters for a decision.
func (r *reporter) facts(rule *removal, s *section) []string {
	if !slices.Contains(rule.Params, namespaces+sep+storageEngine+sep+"data-in-memory") {
		return nil
	}

	var res []string

	if fileSize, ok := s.number("filesize"); ok {
		if files, isList := s.values["files"].([]any); isList && len(files) > 0 {
			line := "Its files have " + size("filesize", fileSize*uint64(len(files)))
			if memorySize, hasSize := s.parent.number("memory-size"); hasSize {
				line += ", and memory-size is " + size("memory-size", memorySize)
			}

			res = append(res, line+".")
		}
	}

	if _, isSet := s.number(writeBlockSize); isSet && older(r.to.Version, version710) {
		res = append(
			res,
			"The guide has max-record-size in the namespace, with the value of write-block-size, which was the "+
				"most for a record.",
		)
	}

	var others []string

	for _, name := range sortedNames(s.values) {
		path, _ := s.child(name)
		if name != typeKey && r.to.Has(path, s.kind) && !r.to.Has(path, typeMemory) {
			others = append(others, r.shownName(path))
		}
	}

	if len(others) > 0 {
		res = append(res, "storage-engine memory doesn't have these, so remove them: "+strings.Join(others, ", ")+".")
	}

	return res
}

// missing returns the item for something that the newer version needs.
func (r *reporter) missing(s *section, name string) *Item {
	if s.path == namespaces+sep+storageEngine && s.kind == typeMemory {
		return r.missingStorage(s)
	}

	path, _ := s.child(name)
	item := &Item{Path: r.shown(s, name), Text: []string{"It is required."}}

	switch path {
	case "service", "service.cluster-name":
		item.Path = "service.cluster-name"
		item.Text = []string{"It is required from 7.0.0 on, with at most 63 bytes."}
		item.Link = url("advanced/special-upgrades/700-upgrade/")
	case namespaces + sep + storageEngine:
		item.Text = []string{"It is required from 7.0.0 on. Without it, the namespace is in memory."}
		item.Link = url("advanced/special-upgrades/700-upgrade/")
	default:
		// A parameter with another name takes its place.
		for _, rule := range r.rules.Removed {
			if _, isSet := s.values[r.nameOf(rule.Params[0])]; isSet && rule.To == path && r.crosses(rule.Version) {
				return nil
			}
		}
	}

	return item
}

func (r *reporter) nameOf(path string) string { return path[strings.LastIndex(path, sep)+1:] }

// missingStorage returns the item for a namespace in memory without the size of its
// storage.
func (r *reporter) missingStorage(s *section) *Item {
	least, _ := toNumber(r.to.Schema(s.path+".data-size", typeMemory)[minimum])

	item := &Item{
		Path: s.shown,
		Text: []string{
			"From 7.0.0 on, storage-engine memory needs one of data-size, device or file. Without persistence, it is " +
				"data-size, the memory for the data, of at least " + size("data-size", least) + ".",
			"To begin with, the guide has memory_used_data_bytes divided by 0.6, and room to grow.",
		},
		Link: url("advanced/special-upgrades/700-upgrade/"),
	}

	if memorySize, ok := s.parent.number("memory-size"); ok {
		item.Text = append(item.Text, "memory-size is "+size("memory-size", memorySize)+
			", but that was for the indexes too, which aren't in data-size.")
	}

	return item
}

// badValue returns the item for a parameter whose value the newer version doesn't
// accept.
func (r *reporter) badValue(e *asconfig.ValidationErr, s *section, name string) *Item {
	path, _ := s.child(name)
	schema := r.to.Schema(path, s.kind)
	item := &Item{Path: r.shown(s, name), Value: value(schema, path, s.values[name])}

	switch e.ErrType {
	case errTooLow, errTooHigh:
		setting, text := minimum, "The least is "
		if e.ErrType == errTooHigh {
			setting, text = maximum, "The most is "
		}

		if limit, ok := toNumber(schema[setting]); ok {
			// The schemas have some limits later than the servers, so this doesn't say since when.
			item.Text = []string{text + size(path, limit) + "."}
			return item
		}
	case errWrongType:
		if text, ok := s.values[name].(string); ok && schema["type"] == "boolean" {
			if text = strings.ToLower(text); text == "yes" || text == "no" {
				item.Value = text
				item.Text = []string{"Use true or false. The server doesn't take yes or no from 7.2.0 on."}
				item.Link = url("release/7-2/")

				return item
			}
		}

		item.Text = []string{e.Description + "."}

		return item
	}

	item.Text = []string{e.Description + "."}

	return item
}
