// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

// Package upgrade reports what a config file needs for a newer server version. It
// changes nothing.
package upgrade

import (
	"bytes"
	_ "embed" // For rules.yaml.
	"fmt"
	"slices"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

//go:embed rules.yaml
var rulesYAML []byte

const docsURL = "https://aerospike.com/docs/database/"

// Kinds of rules. See rules.yaml.
const (
	kindRename   = "rename"
	kindMove     = "move"
	kindComputed = "computed"
	kindDecide   = "decide"
	kindRemove   = "remove"
)

// Conditions on the config, for rules and tasks. See rules.yaml.
const (
	whenInMemory    = "in-memory"
	whenPersistence = "persistence"
	whenGated       = "gated"
	whenMemoryOnly  = "memory-only"
	whenXDR         = "xdr"
)

// rules is the content of rules.yaml, which describes the fields.
type rules struct {
	Removed      []removal     `yaml:"removed"`
	SameDefaults []string      `yaml:"sameDefaults"`
	NewDefaults  []newDefault  `yaml:"newDefaults"`
	Deprecated   []deprecation `yaml:"deprecated"`
	Tasks        []task        `yaml:"tasks"`
	Direct       []direct      `yaml:"direct"`
	XDRDefect    xdrDefect     `yaml:"xdrDefect"`
}

type removal struct {
	Version string   `yaml:"version"`
	Params  []string `yaml:"params"`
	Types   []string `yaml:"types"`
	When    string   `yaml:"when"`
	Kind    string   `yaml:"kind"`
	To      string   `yaml:"to"`
	Off     any      `yaml:"off"`
	Text    string   `yaml:"text"`
	Link    string   `yaml:"link"`
}

type newDefault struct {
	Version string   `yaml:"version"`
	Params  []string `yaml:"params"`
	Types   []string `yaml:"types"`
	Text    string   `yaml:"text"`
	Link    string   `yaml:"link"`
}

type deprecation struct {
	Version string   `yaml:"version"`
	Params  []string `yaml:"params"`
	Value   any      `yaml:"value"`
	Text    string   `yaml:"text"`
	Link    string   `yaml:"link"`
}

type task struct {
	Version string `yaml:"version"`
	When    string `yaml:"when"`
	Text    string `yaml:"text"`
	Link    string `yaml:"link"`
}

type direct struct {
	To   string `yaml:"to"`
	From string `yaml:"from"`
	Link string `yaml:"link"`
}

type xdrDefect struct {
	Link   string `yaml:"link"`
	Ranges []struct {
		First string `yaml:"first"`
		Fixed string `yaml:"fixed"`
	} `yaml:"ranges"`
}

var loadRules = sync.OnceValues(func() (*rules, error) {
	var res rules

	decoder := yaml.NewDecoder(bytes.NewReader(rulesYAML))
	decoder.KnownFields(true)

	if err := decoder.Decode(&res); err != nil {
		return nil, fmt.Errorf("failed to read the rules for upgrades: %w", err)
	}

	return &res, nil
})

// removal returns the rule for what version removed at path, in s or a section in the
// same namespace, or nil.
func (r *rules) removal(version, path, sectionType string, s *section) *removal {
	for i, rule := range r.Removed {
		if rule.Version == version && slices.Contains(rule.Params, path) &&
			(len(rule.Types) == 0 || slices.Contains(rule.Types, sectionType)) &&
			(rule.When != whenInMemory || inMemory(s)) && (rule.When != whenMemoryOnly || memoryOnly(s)) {
			return &r.Removed[i]
		}
	}

	return nil
}

// hasSameDefault returns whether a change of the default of path is only one of the
// schemas.
func (r *rules) hasSameDefault(path string) bool {
	return slices.ContainsFunc(r.SameDefaults, func(same string) bool {
		return path == same || strings.HasPrefix(path, same+".")
	})
}

func url(link string) string {
	if link == "" {
		return ""
	}

	return docsURL + link
}
