// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

//go:build unit

package param_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/aerospike/asconfig/param"
)

func load(t *testing.T, version string) (*param.Schemas, *param.Catalog) {
	t.Helper()

	schemas, err := param.NewSchemas()
	require.NoError(t, err)

	catalog, err := schemas.Catalog(version)
	require.NoError(t, err)

	return schemas, catalog
}

func paths(params []*param.Param) []string {
	var res []string
	for _, p := range params {
		res = append(res, p.Path)
	}

	return res
}

func TestFind(t *testing.T) {
	tests := []struct {
		version, name string
		want          []string
	}{
		{"8.2.1", "sindex-builder-threads", []string{"service.sindex-builder-threads"}},
		{"8.2.1", "Sindex-Builder-Threads", []string{"service.sindex-builder-threads"}},
		{"7.1.0.27", "flush-size", []string{"namespaces.storage-engine.flush-size"}},
		{"8.2.1", "port", []string{
			"network.admin.port", "network.fabric.port", "network.heartbeat.port", "network.service.port",
		}},
		{"8.0.0", "port", []string{
			"network.fabric.port", "network.heartbeat.port", "network.info.port", "network.service.port",
		}},
		{"4.4.0", "nsup-period", []string{"service.nsup-period"}},
		{"8.2.1", "nsup-period", []string{"namespaces.nsup-period"}},
		{"8.2.1", "file", []string{"namespaces.storage-engine.files"}},
		{"8.2.1", "files", []string{"namespaces.storage-engine.files"}},
		{"8.2.1", "network.service.port", []string{"network.service.port"}},
		{"8.2.1", "namespace.set.default-ttl", []string{"namespaces.sets.default-ttl"}},
		{"8.2.1", "namespaces.{a.b}.sets.{c}.default-ttl", []string{"namespaces.sets.default-ttl"}},
		{"8.2.1", "namespaces.{a}b}.replication-factor", []string{"namespaces.replication-factor"}},
		{"8.2.1", "query", []string{"logging.query"}},
		{"8.2.1", "service.port", nil},
		{"8.2.1", "heartbeat", nil},
		{"8.2.1", "name", nil},
		{"8.2.1", "type", nil},
		{"8.2.1", "{", nil},
		{"8.2.1", "", nil},
	}

	for _, tt := range tests {
		t.Run(tt.version+" "+tt.name, func(t *testing.T) {
			_, catalog := load(t, tt.version)
			assert.Equal(t, tt.want, paths(catalog.Find(tt.name)))
		})
	}
}

func TestVariants(t *testing.T) {
	_, catalog := load(t, "8.2.1")

	flushSize := catalog.Param("namespaces.storage-engine.flush-size")
	require.NotNil(t, flushSize)
	assert.Equal(t, []string{"memory", "device"}, flushSize.Types())
	assert.Len(t, flushSize.Variants, 1)
	assert.Equal(t, "flush-size", flushSize.Name())
	assert.Equal(t, "namespaces.storage-engine", flushSize.Section())

	threads := catalog.Param("service.sindex-builder-threads")
	require.NotNil(t, threads)
	assert.Empty(t, threads.Types())
}

func TestCatalogErrors(t *testing.T) {
	schemas, _ := load(t, "8.2.1")

	_, err := schemas.Catalog("99.0.0")
	require.ErrorIs(t, err, param.ErrUnsupportedVersion)

	_, err = schemas.Catalog("eight")
	require.Error(t, err)
}

func TestHint(t *testing.T) {
	tests := []struct {
		name, version, section, sectionType, param, want string

		inConf bool
	}{
		{"misplaced", "8.2.1", "namespaces", "", "sindex-builder-threads", "belongs in service", false},
		{"misplaced, several places", "8.2.1", "service", "", "default-ttl", "belongs in namespaces or namespaces.sets", false},
		{"misplaced in a subsection", "8.2.1", "namespaces", "", "flush-size", "belongs in namespaces.storage-engine", false},
		{"misplaced, singular", "8.2.1", "service", "", "file", "belongs in namespaces.storage-engine", false},
		{"misplaced section", "8.2.1", "", "", "heartbeat", "belongs in network", false},
		{"misplaced top level section", "8.2.1", "service", "", "xdr", "belongs in the top level", false},
		{"moved", "8.2.1", "service", "", "nsup-period", "belongs in namespaces", false},
		{"moved, before", "4.4.0", "namespaces", "", "nsup-period", "belongs in service", false},
		{"removed", "8.2.1", "namespaces.storage-engine", "device", "write-block-size", "removed in 7.1.0", false},
		{"removed section", "8.2.1", "network", "", "info", "removed in 8.1.0", false},
		{"removed logging context", "8.2.1", "logging", "", "info-port", "removed in 8.1.0", false},
		{"not there yet", "7.0.0", "namespaces.storage-engine", "device", "flush-size", "added in 7.1.0", false},
		{"other type", "8.2.1", "namespaces.storage-engine", "memory", "read-page-cache", "only for storage-engine device", false},
		{"right type", "8.2.1", "namespaces.storage-engine", "device", "read-page-cache", "", false},
		{"singular in yaml", "8.2.1", "network.service", "", "address", "did you mean addresses?", false},
		{"letter missing", "8.2.1", "service", "", "proto-fd-mx", "did you mean proto-fd-max?", false},
		{"letters swapped", "8.2.1", "namespaces.sets", "", "disable-eviciton", "did you mean disable-eviction?", false},
		{"upper case", "8.2.1", "service", "", "Proto-fd-max", "did you mean proto-fd-max?", false},
		{"misspelled section", "8.2.1", "namespaces", "", "storage-engin", "did you mean storage-engine?", false},
		{"nothing like it", "8.2.1", "service", "", "nonsense", "", false},
		{"list in yaml", "8.2.1", "namespaces.storage-engine", "device", "devicee", "did you mean devices?", false},
		{"list in conf", "8.2.1", "namespaces.storage-engine", "device", "devicee", "did you mean device?", true},
		{"like the singular", "8.2.1", "network.service", "", "adress", "did you mean address?", true},
		{"section in conf", "8.2.1", "", "", "namespce", "did you mean namespace?", true},
		{"two names that match", "8.2.1", "network", "", "feature-key-file", "belongs in service", false},
		// A module that logs, and not where a section belongs.
		{"logging context's name", "8.2.1", "network", "", "query", "", false},
		{"parameter in logging", "8.2.1", "logging", "", "flush-size", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			schemas, catalog := load(t, tt.version)
			place := param.Place{Section: tt.section, Type: tt.sectionType, InConf: tt.inConf}
			assert.Equal(t, tt.want, schemas.Hint(catalog, place, tt.param))
		})
	}
}

func TestExplain(t *testing.T) {
	tests := []struct{ version, name, want string }{
		{"8.2.1", "write-block-size", "removed in 7.1.0"},
		{"8.2.1", "service.write-block-size", "removed in 7.1.0"},
		{"7.0.0", "flush-size", "added in 7.1.0"},
		{"8.2.1", "flsh-size", "did you mean flush-size?"},
		{"8.2.1", "Flush-size", "did you mean flush-size?"},
		{"8.2.1", "service.query", "belongs in logging"},
		{"8.2.1", "heartbeat", "it is a section: network.heartbeat"},
		{"8.2.1", "network.service", "it is a section: network.service"},
		{"8.2.1", "namespaces.{test}", "it is a section: namespaces"},
		{"8.2.1", "network.feature-key-file", "belongs in service"},
		{"8.2.1", "nonsense", ""},
		{"8.2.1", "{x}", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			schemas, catalog := load(t, tt.version)
			assert.Equal(t, tt.want, schemas.Explain(catalog, tt.name))
		})
	}
}

// If this fails after an update of the schemas, run 'make param-docs'. If the
// reference has no entry for the parameter yet, add it to the list.
func TestEveryParameterHasDocumentation(t *testing.T) {
	undocumented := []string{
		"namespaces.enable-benchmarks-migrate",
		"namespaces.enable-benchmarks-repl",
		"network.heartbeat.port",
		"network.service.port",
		"service.poison-allocations",
		"service.quarantine-allocations",
	}

	schemas, err := param.NewSchemas()
	require.NoError(t, err)

	catalog, err := schemas.Catalog(schemas.Newest())
	require.NoError(t, err)

	var missing []string

	for _, p := range catalog.All() {
		doc, ok, errDoc := p.Doc()
		require.NoError(t, errDoc)

		if !ok && p.Section() != "logging" {
			missing = append(missing, p.Path)
		}

		if ok {
			assert.True(t, strings.HasPrefix(doc.URL(), "https://aerospike.com/docs/database/reference/config/#"))
			assert.NotEmpty(t, doc.Anchor)
			assert.NotContains(t, doc.Summary, "](", p.Path)
			assert.NotContains(t, doc.Summary, ":::", p.Path)
		}
	}

	assert.Equal(t, undocumented, missing)
}

// Parameters with the same name have entries of their own.
func TestDocIsForTheSection(t *testing.T) {
	_, catalog := load(t, "8.2.1")

	for path, anchor := range map[string]string{
		"namespaces.default-ttl":                      "namespace__default-ttl",
		"namespaces.sets.default-ttl":                 "namespace__set__default-ttl",
		"network.admin.port":                          "network__admin__port",
		"network.fabric.port":                         "network__port",
		"namespaces.storage-engine.compression-level": "namespace__compression-level",
		"xdr.dcs.namespaces.compression-level":        "xdr__compression-level",
	} {
		doc, ok, err := catalog.Param(path).Doc()
		require.NoError(t, err)
		assert.True(t, ok, path)
		assert.Equal(t, anchor, doc.Anchor)
	}
}
