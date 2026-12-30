// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

package upgrade

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/aerospike/asconfig/param"
)

const (
	defaultKey    = "default"
	maxRecordSize = "max-record-size"

	guide700 = "advanced/special-upgrades/700-upgrade/"
	guide710 = "advanced/special-upgrades/710-upgrade/"

	// Versions that change what isn't in the schemas.
	version700 = "7.0.0"
	version710 = "7.1.0"
	version800 = "8.0.0"
	version810 = "8.1.0"
	version812 = "8.1.2"
	version821 = "8.2.1"
)

func sortedNames(values map[string]any) []string { return slices.Sorted(maps.Keys(values)) }

// addChanged adds what the newer version does something else with.
func (r *reporter) addChanged() {
	for _, namespace := range r.config.at(namespaces) {
		r.addRecordSize(namespace)

		if r.crosses(version710) {
			r.addPostWriteCache(namespace)
		}
	}

	for _, p := range r.to.All() {
		if r.rules.hasSameDefault(p.Path) || p.Path == namespaces+sep+maxRecordSize {
			continue
		}

		r.addDefaults(p)
	}

	r.addNewDefaults()
	r.addLostDefaults()

	if r.crosses(version810) {
		r.addBindAddresses()
		r.addAccessAddresses()
	}
}

// recordLimit returns the most that a record of a namespace can have in the current
// version if max-record-size is 0 or isn't set, which was the same before 7.1.0.
func (r *reporter) recordLimit(namespace *section) (uint64, bool) {
	storage := storageOf(namespace)

	switch {
	case !older(r.from.Version, version710):
		// This is only for 0. If it isn't set, the default is the same.
		return largestRecord, true
	case storage.kind == typeDevice:
		return writeBlockSizeOf(storage), true
	case storage.kind == typeMemory && older(r.from.Version, version700):
		// There was no such limit.
		return largestRecord, false
	default:
		return largestRecord, true
	}
}

// addRecordSize adds max-record-size if the newer version has another limit without it,
// or with 0.
func (r *reporter) addRecordSize(namespace *section) {
	const defaultLimit = mebibyte

	if older(r.to.Version, version710) {
		return
	}

	limit, isLimit := r.recordLimit(namespace)
	text := "The most for a record was " + size(maxRecordSize, limit) + " before"

	if !isLimit {
		text = "There was no limit before for a namespace in memory, and 8M is the most that it can be"
	}

	item := Item{
		Path: namespace.shown + sep + maxRecordSize,
		Link: url(guide710),
	}

	current, isSet := namespace.number(maxRecordSize)

	switch {
	case !isSet && r.crosses(version710) && limit != defaultLimit:
		item.Text = []string{
			"It isn't set, and its default is 1M from 7.1.0 on. Larger records can't be written any more.",
			text + ". To keep that, set it to " + size(maxRecordSize, limit) + ".",
		}

		r.addTo(&r.report.Changed, item)
	case isSet && current == 0 && !older(r.to.Version, version800):
		// The schema refuses 0, and this is what to use instead.
		item.Text = []string{text + ". Set it to " + size(maxRecordSize, limit) + "."}
		r.addTo(&r.report.Refused, item)
	case isSet && current == 0 && r.crosses(version710) && limit != largestRecord:
		item.Value = "0"
		item.Text = []string{"0 means 8M from 7.1.0 on. " + text + ". To keep that, set it to " +
			size(maxRecordSize, limit) + "."}

		r.addTo(&r.report.Changed, item)
	}
}

// addPostWriteCache adds post-write-cache if the write blocks aren't of the default
// size, which its default was for.
func (r *reporter) addPostWriteCache(namespace *section) {
	storage := storageOf(namespace)
	if storage.isSet(postWriteQueue) || storage.kind != typeDevice || inMemory(namespace) {
		return
	}

	blockSize := writeBlockSizeOf(storage)
	if blockSize == defaultWriteBlockSize {
		return
	}

	cache := size("post-write-cache", postWriteCache(defaultPostWriteQueue*blockSize))

	r.addTo(&r.report.Changed, Item{
		Path: storage.shown + ".post-write-cache",
		Text: []string{
			"It is new in 7.1.0, and its default is 256M for each device.",
			fmt.Sprintf("Before, the default was %d blocks of %s. To keep that, set it to %s.",
				defaultPostWriteQueue, size(writeBlockSize, blockSize), cache),
		},
		Link: url(guide710),
	})
}

// addDefaults adds a parameter whose default differs, wherever the config could have
// it.
func (r *reporter) addDefaults(p *param.Param) {
	for _, s := range r.sectionsFor(p.Section()) {
		sectionType := s.kind
		if s.path == namespaces+sep+storageEngine && !older(r.to.Version, version700) {
			sectionType = r.newStorageType(s)
		}

		newer := r.to.Schema(p.Path, sectionType)
		if newer == nil {
			continue
		}

		path, sinceName := p.Path, ""
		current := r.from.Schema(path, s.kind)

		// It can have another name now.
		if rule := r.renamedTo(p.Path); current == nil && rule != nil &&
			r.rules.removal(rule.Version, rule.Params[0], s.kind, s) == rule {
			path, sinceName = rule.Params[0], r.nameOf(rule.Params[0])
			current = r.from.Schema(path, s.kind)
			s = r.sectionOf(path, s)
		}

		if current == nil || s == nil || fmt.Sprint(current[defaultKey]) == fmt.Sprint(newer[defaultKey]) {
			continue
		}

		r.addDefault(p, s, path, sinceName, current, newer)
	}
}

func (r *reporter) addDefault(p *param.Param, s *section, path, oldName string, current, newer map[string]any) {
	was, is := defaultText(current, path), defaultText(newer, p.Path)
	name := r.nameOf(path)

	item := Item{Path: r.shown(s, name)}

	if doc, ok, err := p.Doc(); err == nil && ok {
		item.Link = doc.URL()
	}

	set, isSet := s.values[name]

	since := r.sinceDefault(p.Path, s)
	if since == "" {
		since = " now"
	}

	switch {
	case isSet && fmt.Sprint(set) == fmt.Sprint(current[defaultKey]) && oldName == "":
		item.Value = value(current, path, set)
		item.Text = []string{fmt.Sprintf("This was the default. It is %s%s.", is, since)}
	case isSet:
		return
	case oldName != "":
		item.Text = []string{
			fmt.Sprintf("It isn't set, and its default was %s. Its replacement, %s, has the default %s.",
				was, r.shownName(p.Path), is),
		}
	default:
		item.Text = []string{fmt.Sprintf("It isn't set. Its default was %s, and is %s%s.",
			was, is, since)}
	}

	r.addTo(&r.report.Changed, item)
}

func (r *reporter) sinceDefault(path string, s *section) string {
	if version := r.changedIn(path, s.kind, defaultKey); version != "" {
		return " from " + version + " on"
	}

	return ""
}

func defaultText(schema map[string]any, path string) string {
	text := value(schema, path, schema[defaultKey])
	if text != "" {
		return text
	}

	if text = strings.TrimSpace(fmt.Sprint(schema[defaultKey])); text == "" || schema[defaultKey] == nil {
		return "nothing"
	}

	return text
}

// renamedTo returns the rule for a parameter that this one replaces since the current
// version, or nil.
func (r *reporter) renamedTo(path string) *removal {
	for i, rule := range r.rules.Removed {
		if rule.To == path && (rule.Kind == kindRename || rule.Kind == kindMove) && r.crosses(rule.Version) {
			return &r.rules.Removed[i]
		}
	}

	return nil
}

// sectionOf returns the section for the old path of what is in s now: s itself, or the
// one that it is in.
func (r *reporter) sectionOf(path string, s *section) *section {
	parent := path[:strings.LastIndex(path, sep)]
	for ; s != nil; s = s.parent {
		if s.path == parent {
			return s
		}
	}

	return nil
}

// sectionsFor returns the sections of the config with the given path. A section that
// has no name or type can be left out of a file, and has its defaults then.
func (r *reporter) sectionsFor(path string) []*section {
	kind, ok := r.to.SectionKind(path)
	if !ok || kind != param.Plain || turnsOn(path) {
		return r.config.at(path)
	}

	i := strings.LastIndex(path, sep)
	parentPath := ""

	if i >= 0 {
		parentPath = path[:i]
	}

	parents := r.config.sections[:1]
	if parentPath != "" {
		parents = r.sectionsFor(parentPath)
	}

	var res []*section

	for _, parent := range parents {
		name := path[i+1:]
		if children := parent.children[name]; len(children) > 0 {
			res = append(res, children...)
			continue
		}

		_, shown := parent.child(name)
		res = append(res, &section{path: path, shown: shown, values: map[string]any{}, parent: parent})
	}

	return res
}

// turnsOn returns whether a feature is on only if its section is there.
func turnsOn(path string) bool {
	top, _, _ := strings.Cut(path, sep)
	return top == "security" || top == "xdr"
}

// addNewDefaults adds the new parameters that change what the server does by default.
func (r *reporter) addNewDefaults() {
	for _, rule := range r.rules.NewDefaults {
		if !r.crosses(rule.Version) {
			continue
		}

		for _, path := range rule.Params {
			name := r.nameOf(path)

			for _, s := range r.sectionsFor(strings.TrimSuffix(path, sep+name)) {
				if s.isSet(name) || r.from.Has(path, s.kind) || !r.to.Has(path, s.kind) ||
					len(rule.Types) > 0 && !slices.Contains(rule.Types, s.kind) {
					continue
				}

				r.addTo(
					&r.report.Changed,
					Item{Path: r.shown(s, name), Text: []string{rule.Text}, Link: url(rule.Link)},
				)
			}
		}
	}
}

// addLostDefaults adds what was on by default, and is gone without a replacement of the
// same meaning.
func (r *reporter) addLostDefaults() {
	for i, rule := range r.rules.Removed {
		if rule.Kind != kindDecide || rule.Off == nil || !r.crosses(rule.Version) {
			continue
		}

		for _, path := range rule.Params {
			name := r.nameOf(path)

			for _, s := range r.config.at(strings.TrimSuffix(path, sep+name)) {
				schema := r.from.Schema(path, s.kind)
				if schema == nil || s.isSet(name) || fmt.Sprint(schema[defaultKey]) == fmt.Sprint(rule.Off) ||
					r.rules.removal(rule.Version, path, s.kind, s) != &r.rules.Removed[i] {
					continue
				}

				r.addTo(&r.report.Changed, Item{
					Path: r.shown(s, name),
					Text: []string{fmt.Sprintf("It isn't set, and its default was %s. It was removed in %s. %s",
						defaultText(schema, path), rule.Version, rule.Text)},
					Link: url(rule.Link),
				})
			}
		}
	}
}

// addDeprecated adds what is in the file that the newer version still accepts.
func (r *reporter) addDeprecated() {
	for _, rule := range r.rules.Deprecated {
		if older(r.to.Version, rule.Version) {
			continue
		}

		for _, path := range rule.Params {
			name := r.nameOf(path)
			for _, s := range r.config.at(strings.TrimSuffix(path, sep+name)) {
				current, isSet := s.values[name]
				if !isSet || !s.isSet(name) || rule.Value != nil && fmt.Sprint(current) != fmt.Sprint(rule.Value) ||
					isDefault(r.from.Schema(path, s.kind), current) || !r.to.Has(path, s.kind) {
					continue
				}

				text := "Deprecated in " + rule.Version + "."
				if rule.Text != "" {
					text += " " + rule.Text
				}

				r.report.Deprecated = append(r.report.Deprecated, Item{
					Path:  r.shown(s, name),
					Value: value(r.to.Schema(path, s.kind), path, current),
					Text:  []string{text},
					Link:  url(rule.Link),
				})
			}
		}
	}

	r.addAddresses()
	r.addProtocols()
}

func isDefault(schema map[string]any, current any) bool {
	return schema != nil && schema[defaultKey] != nil && fmt.Sprint(schema[defaultKey]) == fmt.Sprint(current)
}

// addAddresses adds the ports without an address, which are on every one of the host.
func (r *reporter) addAddresses() {
	if older(r.to.Version, version810) {
		return
	}

	for _, path := range []string{networkService, networkFabric, "network.admin"} {
		for _, s := range r.config.at(path) {
			for port, addresses := range map[string]string{portKey: addresses, tlsPortKey: tlsAddresses} {
				item := Item{
					Path: r.shown(s, addresses),
					Text: []string{"It isn't set, which means any. Leaving it out is deprecated in 8.1.0."},
					Link: url("release/8-1-0/"),
				}

				if number, _ := s.number(
					port,
				); number == 0 || s.isSet(addresses) ||
					find(r.report.Changed, item.Path) != nil {
					continue
				}

				r.report.Deprecated = append(r.report.Deprecated, item)
			}
		}
	}
}

// addProtocols adds the versions of TLS that the next major release doesn't have.
func (r *reporter) addProtocols() {
	if older(r.to.Version, version821) {
		return
	}

	for _, s := range r.config.at("network.tls") {
		text, _ := s.values["protocols"].(string)

		for _, protocol := range strings.FieldsFunc(text, func(c rune) bool { return c == ',' || c == ' ' }) {
			if protocol = strings.TrimPrefix(protocol, "+"); protocol == "TLSv1" || protocol == "TLSv1.1" {
				r.addTo(&r.report.Deprecated, Item{
					Path: s.shown + ".protocols",
					Text: []string{protocol + " is deprecated in 8.2.1."},
					Link: url("release/8-2-1/"),
				})
			}
		}
	}
}

// find returns the item with the given path, or nil.
func find(items []Item, path string) *Item {
	i := slices.IndexFunc(items, func(item Item) bool { return item.Path == path })
	if i < 0 {
		return nil
	}

	return &items[i]
}

// addTasks adds what to do or know that isn't in the config.
func (r *reporter) addTasks() {
	r.addPath()
	r.addXDRDefect()

	for _, t := range r.rules.Tasks {
		if r.crosses(t.Version) && r.config.is(t.When) {
			r.report.Tasks = append(r.report.Tasks, Item{Text: []string{t.Text}, Link: url(t.Link)})
		}
	}
}

// addPath adds the versions that the upgrade may have to go through.
func (r *reporter) addPath() {
	target := r.to.Version

	for _, d := range r.rules.Direct {
		if older(target, d.To) || !older(r.from.Version, d.From) {
			continue
		}

		shown := target
		if target == r.to.Version {
			shown = r.report.To
		}

		r.report.Tasks = append(r.report.Tasks, Item{
			Text: []string{fmt.Sprintf("The documentation has a direct upgrade to %s only from %s and later. "+
				"For a version in between, make a report too, since each one needs a file of its own.", shown, d.From)},
			Link: url(d.Link),
		})

		target = d.From
	}
}

// addXDRDefect adds the steps for a cluster that uses XDR with a release that has the
// defect AER-6898.
func (r *reporter) addXDRDefect() {
	if !r.config.is(whenXDR) {
		return
	}

	const (
		partsWithHotfix = 4
		// lastHotfix is more than any release has.
		lastHotfix = ".999999"
	)

	first, last := r.report.From, r.report.From
	if len(strings.Split(r.report.From, sep)) < partsWithHotfix {
		first, last = r.from.Version+".0", r.from.Version+lastHotfix
	}

	for _, defect := range r.rules.XDRDefect.Ranges {
		if older(last, defect.First) || !older(first, defect.Fixed) {
			continue
		}

		text := r.report.From + " has the defect AER-6898 in XDR. The upgrade needs the steps of the guide."

		if older(first, defect.First) || !older(last, defect.Fixed) {
			text = "Releases of " + r.from.Version + " from " + defect.First + " on have the defect AER-6898 in XDR, up to " +
				defect.Fixed + ", which has the fix. An upgrade from one of them needs the steps of the guide."
		}

		r.report.Tasks = append(r.report.Tasks, Item{Text: []string{text}, Link: url(r.rules.XDRDefect.Link)})
	}
}
