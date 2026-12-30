// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

//go:build unit

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSummary(t *testing.T) {
	tests := []struct{ name, description, want string }{
		{"one paragraph", "Number of\nthreads.\n", "Number of threads."},
		{"first of two", "First.\n\nSecond.", "First."},
		{"line break", "First.<br/>Second.", "First."},
		{"link and code", "See [`a-b`](/docs#x) and **c**.", "See a-b and c."},
		{"placeholder", "Set to `<cluster-name>`.", "Set to <cluster-name>."},
		{"only the range", "Allowable range: -10 to 22.\n\nThe level.", "The level."},
		{"only the options", "Options: `none`, `zstd`.\n\nThe mode.", "The mode."},
		{"not only the options", "Options for debugging.", "Options for debugging."},
		{"note about the name", "**Note**: Not the other one.\n\nThe level.", "The level."},
		{"note block", "The time.\n:::note\nMore.\n:::", "The time."},
		{"starts with a note block", ":::note\nMore.\n:::\n\nThe time.", "The time."},
		{"list", "The address of:\n* one\n* two", "The address of."},
		{"list after a sentence", "The size. One of:\n\n* 1", "The size."},
		{"example", "The size. For example, 1M. Up to 8M.", "The size. Up to 8M."},
		{"abbreviation", "A path, e.g. /a. More.", "A path, e.g. /a. More."},
		{"one of the values", "false: Off.\n\nThe mode.", "The mode."},
		{"empty", "", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { assert.Equal(t, tt.want, summary(tt.description)) })
	}
}

func TestSummaryIsShort(t *testing.T) {
	sentence := strings.Repeat("a", 150) + "."
	assert.Equal(t, "A"+sentence+" B"+sentence, summary("A"+sentence+" B"+sentence+" C"+sentence))

	// At least one sentence.
	assert.Equal(t, strings.Repeat("a", 500)+".", summary(strings.Repeat("a", 500)+". B."))
}

func TestFindEntry(t *testing.T) {
	entries := []entry{
		{Name: "port", Anchor: "admin", Context: "network", Subcontext: "admin"},
		{Name: "port", Anchor: "fabric", Context: "network", Subcontext: "fabric"},
		{Name: "address", Anchor: "address", Context: "network", Subcontext: "service, fabric"},
		{Name: "default-ttl", Anchor: "ns", Context: "namespace"},
		{Name: "default-ttl", Anchor: "set", Context: "namespace", Subcontext: "set"},
		{Name: "level", Anchor: "xdr", Context: "xdr", Subcontext: "dc/namespace"},
	}

	for path, want := range map[string]string{
		"network.admin.port":          "admin",
		"network.service.port":        "",
		"network.fabric.addresses":    "address",
		"network.heartbeat.address":   "",
		"namespaces.default-ttl":      "ns",
		"namespaces.sets.default-ttl": "set",
		"xdr.dcs.namespaces.level":    "xdr",
		"service.port":                "",
	} {
		var got string
		if e := find(entries, path); e != nil {
			got = e.Anchor
		}

		assert.Equal(t, want, got, path)
	}
}

func TestRun(t *testing.T) {
	source, output := t.TempDir(), filepath.Join(t.TempDir(), "docs.json")
	require.ErrorIs(t, run(source, output), errNoEntries)

	text := "name: sindex-builder-threads\nanchor: service__sindex-builder-threads\ncontext: service\ndescription: Threads < 33.\n"
	require.NoError(t, os.WriteFile(filepath.Join(source, "a.yaml"), []byte(text), 0o600))
	require.NoError(t, run(source, output))

	got, err := os.ReadFile(output)
	require.NoError(t, err)
	assert.JSONEq(t, `{"service.sindex-builder-threads":
		{"anchor": "service__sindex-builder-threads", "summary": "Threads < 33."}}`, string(got))
}
