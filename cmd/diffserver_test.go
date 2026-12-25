// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

//go:build unit

package cmd

import (
	"maps"
	"testing"

	asConf "github.com/aerospike/aerospike-management-lib/asconfig"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testServer is a server started from testFile.
func testServer() *serverInfo {
	changed := map[string]any{
		"logging.{console}.<index>":                 0,
		"logging.{console}.name":                    "console",
		"logging.{console}.any":                     "INFO",
		"namespaces.{test}.<index>":                 0,
		"namespaces.{test}.name":                    "test",
		"namespaces.{test}.index-type.type":         "shmem",
		"namespaces.{test}.sindex-type.type":        "shmem",
		"namespaces.{test}.storage-engine.type":     "memory",
		"namespaces.{test}.nsup-period":             uint64(300),
		"network.heartbeat.mode":                    "mesh",
		"network.heartbeat.mtu":                     int64(1500),
		"network.heartbeat.port":                    int64(3002),
		"network.heartbeat.mesh-seed-address-ports": []string{"10.0.0.3:3002", "10.0.0.2:3002"},
		"service.batch-index-threads":               int64(8),
		"service.node-id":                           "BB9000000000001",
		"service.service-threads":                   int64(8),
	}

	all := maps.Clone(changed)
	delete(all, "logging.{console}.any")
	maps.Copy(all, map[string]any{
		"logging.{console}.misc":                   "INFO",
		"logging.{console}.hb":                     "INFO",
		"logging.{console}.info":                   "INFO",
		"namespaces.{test}.replication-factor":     int64(2),
		"namespaces.{test}.enable-benchmarks-read": false,
		"network.heartbeat.addresses":              []string{"10.8.0.1"},
		"service.feature-key-files":                []string{"/etc/aerospike/features.conf"},
		"service.microsecond-histograms":           false,
	})

	return &serverInfo{
		changed: changed,
		all:     all,
		defaults: map[string]any{
			"namespaces._.replication-factor":        uint64(2),
			"namespaces._.storage-engine.encryption": "aes-128",
		},
		hosts:  []string{"node1.example.com", "10.0.0.1"},
		lookup: func(string) []string { return nil },
	}
}

func testFile() map[string]any {
	return map[string]any{
		"logging.{console}.<index>":                 0,
		"logging.{console}.name":                    "console",
		"logging.{console}.any":                     "info",
		"namespaces.{test}.<index>":                 0,
		"namespaces.{test}.name":                    "test",
		"namespaces.{test}.storage-engine.type":     "memory",
		"namespaces.{test}.nsup-period":             uint64(300),
		"network.heartbeat.mode":                    "mesh",
		"network.heartbeat.port":                    int64(3002),
		"network.heartbeat.mesh-seed-address-ports": []string{"10.0.0.1:3002", "10.0.0.2:3002", "10.0.0.3:3002"},
	}
}

func TestDiffWithServer(t *testing.T) {
	tests := map[string]struct {
		file   map[string]any // Changes to testFile.
		server map[string]any // Changes to the server at runtime.
		want   []string
	}{
		"the file that the server was started from": {},
		"a file that sets defaults": {
			file: map[string]any{
				"logging.{console}.misc":                      "info",
				"namespaces.{test}.replication-factor":        int64(2),
				"namespaces.{test}.enable-benchmarks-read":    false,
				"namespaces.{test}.index-type.type":           "shmem",
				"namespaces.{test}.storage-engine.encryption": "aes-128",
				"service.feature-key-file":                    "/etc/aerospike/features.conf",
				"service.microsecond-histograms":              false,
			},
		},
		"another value than the server's default": {
			file: map[string]any{
				"namespaces.{test}.replication-factor": int64(3),
				"service.feature-key-file":             "/opt/features.conf",
			},
			want: []string{
				"namespaces.{test}.replication-factor:\n\t<: 3\n\t>: 2\n",
				"service.feature-key-file:\n\t<: /opt/features.conf\n\t>: [/etc/aerospike/features.conf]\n",
			},
		},
		"changed at runtime": {
			server: map[string]any{
				"namespaces.{test}.nsup-period":        uint64(120),
				"namespaces.{test}.replication-factor": int64(1),
			},
			want: []string{
				"namespaces.{test}.nsup-period:\n\t<: 300\n\t>: 120\n",
				">: namespaces.{test}.replication-factor\n",
			},
		},
		"a setting that the server doesn't report": {
			file: map[string]any{"namespaces.{test}.storage-engine.encryption": "aes-256"},
			want: []string{"<: namespaces.{test}.storage-engine.encryption\n"},
		},
		"a namespace that the server doesn't have": {
			file: map[string]any{
				"namespaces.{gone}.name":               "gone",
				"namespaces.{gone}.replication-factor": int64(2),
			},
			want: []string{"<: namespaces.{gone}.name\n", "<: namespaces.{gone}.replication-factor\n"},
		},
		"a set that was only written to": {
			server: map[string]any{"namespaces.{test}.sets.{demo}.name": "demo"},
		},
		"a set that was configured": {
			server: map[string]any{
				"namespaces.{test}.sets.{demo}.name":             "demo",
				"namespaces.{test}.sets.{demo}.disable-eviction": true,
			},
			want: []string{">: namespaces.{test}.sets.{demo}.disable-eviction\n"},
		},
		"the server's own sets": {
			server: map[string]any{
				"namespaces.{test}.sets.{<ERO~MRT}.name":             "<ERO~MRT",
				"namespaces.{test}.sets.{<ERO~MRT}.disable-eviction": true,
			},
		},
		"another index type": {
			server: map[string]any{"namespaces.{test}.index-type.type": "flash"},
			want:   []string{">: namespaces.{test}.index-type.type\n"},
		},
		"values that the file sets instead of the server choosing them": {
			file: map[string]any{"service.service-threads": int64(16), "network.heartbeat.mtu": int64(1500)},
			want: []string{"service.service-threads:\n\t<: 16\n\t>: 8\n"},
		},
		"empty sections": {
			file: map[string]any{"mod-lua": asConf.Conf{}, "logging": nil},
		},
		"security only in the file": {
			file: map[string]any{"security": asConf.Conf{}},
			want: []string{"<: security\n"},
		},
		"security only on the server": {
			server: map[string]any{"security": asConf.Conf{}},
			want:   []string{">: security\n"},
		},
		"an empty security section on the server, and one with defaults in the file": {
			file:   map[string]any{"security.log.report-violation": false},
			server: map[string]any{"security": asConf.Conf{}, "security.log.report-violation": false},
		},
		"another seed": {
			file: map[string]any{"network.heartbeat.mesh-seed-address-ports": []string{"10.0.0.1:3002", "10.0.0.2:3002"}},
			want: []string{"network.heartbeat.mesh-seed-address-ports:\n\t<: [10.0.0.2:3002]\n\t>: [10.0.0.3:3002 10.0.0.2:3002]\n"},
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			file, srv := testFile(), testServer()
			maps.Copy(file, tc.file)
			maps.Copy(srv.changed, tc.server)
			maps.Copy(srv.all, tc.server)

			diffs, _ := diffWithServer(file, srv)
			assert.Equal(t, tc.want, diffs)
		})
	}
}

func TestDiffWithServerNamesWhatItDoesNotCompare(t *testing.T) {
	_, chosen := diffWithServer(testFile(), testServer())
	assert.Equal(t, []string{
		"network.heartbeat.mtu (1500)",
		"service.batch-index-threads (8)",
		"service.node-id (BB9000000000001)",
		"service.service-threads (8)",
	}, chosen)
}

func TestDiffWithServerCommunityEdition(t *testing.T) {
	enterpriseOnly := map[string]any{
		"namespaces.{test}.index-type.type":        "mem",
		"namespaces.{test}.prefer-uniform-balance": false,
		"service.tls-refresh-period":               int64(0),
	}

	srv := testServer()
	maps.Copy(srv.changed, enterpriseOnly)

	diffs, _ := diffWithServer(testFile(), srv)
	assert.Len(t, diffs, len(enterpriseOnly))

	srv.community = true

	diffs, _ = diffWithServer(testFile(), srv)
	assert.Empty(t, diffs)
}

// The server reports the level of each context, never "any".
func TestDiffWithServerLogging(t *testing.T) {
	const sink = "logging.{console}."

	tests := map[string]struct {
		file, server map[string]any // Levels by context.
		want         []string
	}{
		"any": {
			file:   map[string]any{"any": "info"},
			server: map[string]any{"misc": "INFO", "hb": "INFO", "info": "INFO"},
		},
		"most contexts have another level than any": {
			file:   map[string]any{"any": "warning", "misc": "info", "hb": "info"},
			server: map[string]any{"misc": "INFO", "hb": "INFO", "info": "WARNING"},
		},
		"no any, and the default for the rest": {
			file:   map[string]any{"misc": "info"},
			server: map[string]any{"misc": "INFO", "hb": "CRITICAL", "info": "CRITICAL"},
		},
		"a context that the file names": {
			file:   map[string]any{"any": "info", "hb": "info"},
			server: map[string]any{"misc": "INFO", "hb": "DEBUG", "info": "INFO"},
			want:   []string{sink + "hb:\n\t<: info\n\t>: DEBUG\n"},
		},
		"a context that the file leaves to any": {
			file:   map[string]any{"any": "info"},
			server: map[string]any{"misc": "INFO", "hb": "DEBUG", "info": "INFO"},
			want:   []string{sink + "hb:\n\t<: info\n\t>: DEBUG\n"},
		},
		"every context that the file leaves to any": {
			file:   map[string]any{"any": "info", "hb": "info"},
			server: map[string]any{"misc": "DEBUG", "hb": "INFO", "info": "DEBUG"},
			want:   []string{sink + "any:\n\t<: info\n\t>: DEBUG\n"},
		},
		"a context that the file leaves out, without any": {
			file:   map[string]any{"misc": "info", "hb": "info"},
			server: map[string]any{"misc": "INFO", "hb": "INFO", "info": "INFO"},
			want:   []string{sink + "info:\n\t<: critical\n\t>: INFO\n"},
		},
		"a syslog sink's settings aren't contexts": {
			file:   map[string]any{"any": "info", "tag": "info"},
			server: map[string]any{"misc": "INFO", "hb": "INFO", "info": "INFO", "tag": "debug"},
			want:   []string{sink + "tag:\n\t<: info\n\t>: debug\n"},
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			file, srv := testFile(), testServer()
			delete(file, sink+"any")

			for context, level := range tc.file {
				file[sink+context] = level
			}

			for context, level := range tc.server {
				srv.all[sink+context] = level
			}

			diffs, _ := diffWithServer(file, srv)
			assert.Equal(t, tc.want, diffs)
		})
	}
}

func TestIsSelf(t *testing.T) {
	srv := testServer()
	srv.hosts = append(srv.hosts, "fd00::1")
	srv.lookup = func(host string) []string {
		return map[string][]string{"seed1.local": {"10.0.0.1"}, "seed2.local": {"10.0.0.2"}}[host]
	}

	for seed, want := range map[string]bool{
		"10.0.0.1:3002":          true, // Its service address.
		"10.8.0.1:3002":          true, // Its heartbeat address.
		"node1.example.com:3002": true, // The host that asconfig connects to.
		"NODE1.example.com:3002": true,
		"127.0.0.1:3002":         true,
		"localhost:3002":         true,
		"::1:3002":               true,
		"fd00:0::1:3002":         true,
		"[fd00::1]:3002":         true,
		"seed1.local:3002":       true, // Resolves to its service address.
		"10.0.0.1:3003":          false,
		"10.0.0.2:3002":          false,
		"seed2.local:3002":       false,
		"unknown.local:3002":     false,
		"10.0.0.1":               false,
		"":                       false,
	} {
		assert.Equal(t, want, srv.isSelf(seed, "3002"), seed)
	}
}

func TestDiffWithServerOnlySeedIsSelf(t *testing.T) {
	const key = "network.heartbeat.mesh-seed-address-ports"

	file, srv := testFile(), testServer()
	file[key] = []string{"10.0.0.1:3002"}

	delete(srv.changed, key)
	delete(srv.all, key)

	diffs, _ := diffWithServer(file, srv)
	require.Empty(t, diffs)
	assert.Equal(t, []string{"10.0.0.1:3002"}, file[key], "the file's settings are changed")
}
