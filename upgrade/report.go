// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

package upgrade

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	lib "github.com/aerospike/aerospike-management-lib"
	"github.com/aerospike/aerospike-management-lib/asconfig"
	"github.com/go-logr/logr"

	"github.com/aerospike/asconfig/conf"
	"github.com/aerospike/asconfig/param"
)

// ErrNotNewer is for a version to upgrade to that isn't newer.
var ErrNotNewer = errors.New("the version to upgrade to has to be newer than the current one")

// Item is something in a config that an upgrade is about.
type Item struct {
	// Path has the names of sections in braces, as 'asconfig diff files' prints it.
	Path string
	// Value is the current value, if it can be shown.
	Value string
	// Text is what to know or do, a line for each thing.
	Text []string
	// Link is to the documentation, or empty.
	Link string
}

// Report is what a config needs for a newer version.
type Report struct {
	From, To string
	// Refused is what isn't valid for the newer version. It doesn't start with most of it.
	Refused []Item
	// Changed is what the newer version does something else with, without an error.
	Changed []Item
	// Deprecated is what the newer version still accepts.
	Deprecated []Item
	// Tasks are what to do or know that isn't in the config. They have no path.
	Tasks []Item
}

// reporter makes one report.
type reporter struct {
	rules    *rules
	schemas  *param.Schemas
	from, to *param.Catalog
	// versions are those of the schemas from the current one to the newer one.
	versions []string
	config   *config
	format   asconfig.Format
	report   *Report
}

// NewReport returns what a config from a file of the given format needs to go from one
// server version to a newer one. The versions can have the number of a hotfix, such as
// 7.1.0.27, which matters for known defects.
func NewReport(log logr.Logger, schemas *param.Schemas, handler conf.ConfHandler, format asconfig.Format,
	from, to string) (*Report, error) {
	r := &reporter{schemas: schemas, format: format, report: &Report{From: from, To: to}}

	var err error

	if r.rules, err = loadRules(); err != nil {
		return nil, err
	}

	if r.from, err = schemas.Catalog(from); err != nil {
		return nil, err
	}

	if r.to, err = schemas.Catalog(to); err != nil {
		return nil, err
	}

	all := schemas.Versions()
	first, last := slices.Index(all, r.from.Version), slices.Index(all, r.to.Version)

	if last <= first {
		return nil, fmt.Errorf("%w: %s to %s", ErrNotNewer, from, to)
	}

	r.versions = all[first : last+1]

	if r.config, err = readConfig(handler); err != nil {
		return nil, err
	}

	if err = r.addRefused(log, handler); err != nil {
		return nil, err
	}

	r.addRulesWithoutSchema()
	r.addChanged()
	r.addDeprecated()
	r.addTasks()

	// The namespaces of a conf file are read in any order.
	for _, items := range [][]Item{r.report.Refused, r.report.Changed, r.report.Deprecated} {
		slices.SortStableFunc(items, func(a, b Item) int { return strings.Compare(a.Path, b.Path) })
	}

	return r.report, nil
}

// Clean returns whether the config is valid for the newer version as it is.
func (r *Report) Clean() bool { return len(r.Refused) == 0 }

// crosses returns whether the upgrade gets to or past version.
func (r *reporter) crosses(version string) bool {
	return older(r.from.Version, version) && !older(r.to.Version, version)
}

// older returns whether version a comes before b.
func older(a, b string) bool {
	res, err := lib.CompareVersions(a, b)
	return err == nil && res < 0
}

// removedIn returns the version that removed what is at path, or "".
func (r *reporter) removedIn(path, sectionType string) string {
	for i := 1; i < len(r.versions); i++ {
		before, errBefore := r.schemas.Catalog(r.versions[i-1])
		after, errAfter := r.schemas.Catalog(r.versions[i])

		if errBefore == nil && errAfter == nil && before.Has(path, sectionType) && !after.Has(path, sectionType) {
			return r.versions[i]
		}
	}

	return ""
}

// changedIn returns the version since when a setting of a parameter has the value that
// the newer version has, or "" if it is the same all the time.
func (r *reporter) changedIn(path, sectionType, setting string) string {
	last := fmt.Sprint(r.to.Schema(path, sectionType)[setting])

	var res string

	for i, version := range r.versions {
		catalog, err := r.schemas.Catalog(version)
		if err != nil {
			return ""
		}

		schema := catalog.Schema(path, sectionType)
		if (schema == nil || fmt.Sprint(schema[setting]) != last) && i+1 < len(r.versions) {
			res = r.versions[i+1]
		}
	}

	return res
}

// shown returns a path as it is in the file.
func (r *reporter) shown(s *section, name string) string {
	_, path := s.child(name)
	return singular(path, r.format)
}

// shownName is shown for only the name.
func (r *reporter) shownName(path string) string {
	return singular(path[strings.LastIndex(path, sep)+1:], r.format)
}

// value returns the value as text if the parameter is a number, a boolean, or one of a
// list of values. Any other can be a secret, and so can that of an unknown parameter.
func value(schema map[string]any, path string, value any) string {
	switch v := value.(type) {
	case bool:
		if schema != nil {
			return strconv.FormatBool(v)
		}
	case string:
		allowed, _ := schema["enum"].([]any)
		if slices.Contains(allowed, value) {
			return v
		}
	default:
		// In YAML, a password can look like a number.
		if number, ok := toNumber(value); ok && schema["type"] == "integer" {
			return size(path, number)
		}
	}

	return ""
}

// size returns the number with a unit if path is that of a size.
func size(path string, number uint64) string {
	name := path[strings.LastIndex(path, sep)+1:]
	isSize := slices.ContainsFunc([]string{"size", "cache", "budget", "size-limit"}, func(suffix string) bool {
		return name == suffix || strings.HasSuffix(name, "-"+suffix) || name == "filesize"
	})

	if !isSize {
		return strconv.FormatUint(number, 10)
	}

	const kilo = 1024

	units, unit := []string{"", "K", "M", "G", "T", "P"}, 0
	for number >= kilo && number%kilo == 0 && unit < len(units)-1 {
		number, unit = number/kilo, unit+1
	}

	return strconv.FormatUint(number, 10) + units[unit]
}
