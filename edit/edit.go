// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

// Package edit sets parameters in the text of a config file, and leaves the rest of
// the text, with its comments and order, as it is.
package edit

import (
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strings"

	"github.com/aerospike/aerospike-management-lib/asconfig"
	"github.com/go-logr/logr"

	"github.com/aerospike/asconfig/param"
)

var (
	// ErrSetting is for a setting that can't be made. The text has its path, and not
	// its value, which can be a secret.
	ErrSetting = errors.New("can't set")

	errLineEnds         = errors.New("the file has ends of lines that asconfig can't change")
	errUnexpectedChange = errors.New("the change would affect something else in the file")
)

// otherLineEnd is what ends a line in YAML, other than the usual ones.
var otherLineEnd = regexp.MustCompile(`\r([^\n]|$)|[\x{85}\x{2028}\x{2029}]`)

// step is a section on the way to a parameter.
type step struct {
	section string // as in the schemas, such as namespaces
	name    string // of a named section
	kind    param.Kind
}

// target is a parameter in a config file, and its new value.
type target struct {
	param *param.Param
	steps []step
	value value
}

// key returns the path as 'asconfig diff files' prints it, which is also the key in
// a flat config.
func (t target) key() string { return pathOf(t.steps) + "." + t.param.Name() }

func (t target) errorf(format string, args ...any) error {
	return fmt.Errorf("%w %s: %w", ErrSetting, t.key(), fmt.Errorf(format, args...)) //nolint:err113 // The text varies.
}

func pathOf(steps []step) string {
	parts := make([]string, 0, len(steps))

	for _, s := range steps {
		parts = append(parts, s.section)
		if s.kind == param.Named {
			parts = append(parts, "{"+s.name+"}")
		}
	}

	return strings.Join(parts, ".")
}

// Editor sets parameters for one server version.
type Editor struct {
	schemas *param.Schemas
	catalog *param.Catalog
	log     logr.Logger
}

// NewEditor returns an Editor for the version.
func NewEditor(schemas *param.Schemas, catalog *param.Catalog, log logr.Logger) *Editor {
	return &Editor{schemas: schemas, catalog: catalog, log: log}
}

// Set returns src with the settings, each <path>=<value>. If one can't be made, it
// returns an error for each of those. It doesn't validate the result.
func (e *Editor) Set(src []byte, format asconfig.Format, settings []string) ([]byte, error) {
	before, err := e.parse(src, format)
	if err != nil {
		return nil, err
	}

	var errs []error

	targets, seen := make([]target, 0, len(settings)), map[string]bool{}

	for _, setting := range settings {
		t, errTarget := e.resolve(setting, before, format)

		switch {
		case errTarget != nil:
			errs = append(errs, errTarget)
		case seen[t.key()]:
			errs = append(errs, t.errorf("it is given more than once"))
		default:
			seen[t.key()] = true

			targets = append(targets, t)
		}
	}

	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}

	text := newText(src)

	if format == asconfig.YAML && otherLineEnd.Match(src) {
		return nil, errLineEnds
	}

	for _, t := range targets {
		if err = e.setIn(text, format, t); err != nil {
			errs = append(errs, err)
		}
	}

	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}

	res := text.bytes()

	after, err := e.parse(res, format)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUnexpectedChange, err)
	}

	if err = checkChanges(before, after, targets); err != nil {
		return nil, err
	}

	return res, nil
}

func (e *Editor) setIn(text *text, format asconfig.Format, t target) error {
	if format == asconfig.YAML {
		return setInYAML(text, t)
	}

	return setInConf(text, t)
}

// parse returns the config as a map from the path of each setting to its value.
func (e *Editor) parse(src []byte, format asconfig.Format) (asconfig.Conf, error) {
	cfg, err := asconfig.NewASConfigFromBytes(e.log, src, format)
	if err != nil {
		return nil, err
	}

	return *cfg.GetFlatMap(), nil
}

// checkChanges returns an error if the config that was read from the edited text
// doesn't have the new values, or differs in anything else.
func checkChanges(before, after asconfig.Conf, targets []target) error {
	want := map[string]value{}
	for _, t := range targets {
		want[t.key()] = t.value
	}

	for key, v := range want {
		if got, ok := after[key]; !ok || fmt.Sprint(got) != fmt.Sprint(v.parsed) {
			return fmt.Errorf("%w %s: %w", ErrSetting, key, errUnexpectedChange)
		}
	}

	isExpected := func(key string) bool {
		if _, ok := want[key]; ok {
			return true
		}

		// A section that was empty or missing.
		for path := range want {
			if strings.HasPrefix(path, key+".") && isSection(before[key]) && isSection(after[key]) {
				return true
			}
		}

		return false
	}

	for _, keys := range []asconfig.Conf{before, after} {
		for key := range keys {
			if !reflect.DeepEqual(before[key], after[key]) && !isExpected(key) {
				return fmt.Errorf("%w: %s", errUnexpectedChange, key)
			}
		}
	}

	return nil
}

func isSection(v any) bool {
	if v == nil {
		return true
	}

	section, ok := v.(asconfig.Conf)

	return ok && len(section) == 0
}
