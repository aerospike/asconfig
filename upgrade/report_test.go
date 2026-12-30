// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

//go:build unit

package upgrade

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/aerospike/aerospike-management-lib/asconfig"
	"github.com/go-logr/logr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/aerospike/asconfig/param"
	"github.com/aerospike/asconfig/schema"
)

func TestMain(m *testing.M) {
	schemas, err := schema.NewSchemaMap()
	if err != nil {
		panic(err)
	}

	asconfig.InitFromMap(logr.Discard(), schemas)
	os.Exit(m.Run())
}

func parse(t *testing.T, text string, format asconfig.Format) *asconfig.AsConfig {
	t.Helper()

	res, err := asconfig.NewASConfigFromBytes(logr.Discard(), []byte(text), format)
	require.NoError(t, err)

	return res
}

func report(t *testing.T, text string, format asconfig.Format, from, to string) *Report {
	t.Helper()

	schemas, err := param.NewSchemas()
	require.NoError(t, err)

	res, err := NewReport(logr.Discard(), schemas, parse(t, text, format), format, from, to)
	require.NoError(t, err)

	return res
}

// conf returns a config with the given content of the service and network sections, and
// namespaces.
func confText(service, network, rest string) string {
	return "service {\n cluster-name prod\n" + service + "}\nlogging {\n console {\n context any info\n }\n}\n" +
		"network {\n service {\n address any\n port 3000\n }\n heartbeat {\n mode mesh\n port 3002\n }\n" +
		" fabric {\n address any\n port 3001\n }\n" + network + "}\n" + rest
}

func namespace(settings, storage string) string {
	return "namespace test {\n replication-factor 2\n" + settings + " storage-engine " + storage + "\n}\n"
}

func paths(items []Item) []string {
	var res []string
	for _, item := range items {
		res = append(res, item.Path)
	}

	return res
}

// TestGuides has the examples of the special upgrade guides.
func TestGuides(t *testing.T) {
	const storage = "namespaces.{test}.storage-engine"

	tests := []struct {
		name, text, from, to string
		refused, changed     map[string]string // part of the text for each path
	}{
		{
			"in memory with persistence",
			confText("", "", namespace(" memory-size 8G\n", "device {\n file /a.dat\n file /b.dat\n"+
				" filesize 4G\n data-in-memory true\n write-block-size 2M\n read-page-cache true\n post-write-queue 512\n}")),
			"6.4.0",
			"7.0.0",
			map[string]string{
				"namespaces.{test}.memory-size": "The server allocates the memory for the data when it starts",
				storage + ".data-in-memory": "Its files have 8G, and memory-size is 8G.\nThe guide has max-record-size in the namespace, " +
					"with the value of write-block-size, which was the most for a record.\nstorage-engine memory doesn't have " +
					"these, so remove them: post-write-queue, read-page-cache, write-block-size.",
			},
			nil,
		},
		{
			"in memory with persistence, to 7.1",
			confText("", "", namespace(
				" memory-size 8G\n",
				"device {\n file /a.dat\n filesize 4G\n data-in-memory true\n write-block-size 2M\n read-page-cache true\n"+
					" post-write-queue 512\n}",
			)),
			"6.4.0",
			"7.1.0",
			map[string]string{
				"namespaces.{test}.memory-size": "allocates the memory",
				storage + ".data-in-memory":     "storage-engine memory doesn't have these, so remove them: read-page-cache.",
				storage + ".write-block-size":   "Set max-record-size in namespaces.{test} to 2M, which was the most for a record. Set flush-size in storage-engine to 2M",
				storage + ".post-write-queue":   "Remove it. A namespace in memory has no such cache.",
			},
			map[string]string{"namespaces.{test}.max-record-size": "set it to 2M"},
		},
		{
			"in memory only",
			confText("", "", namespace(" memory-size 8G\n", "memory")),
			"6.4.0",
			"7.0.0",
			map[string]string{
				"namespaces.{test}.memory-size": "the indexes use memory outside of it",
				storage:                         "at least 1G",
			},
			nil,
		},
		{
			"on devices",
			confText("", "", namespace(" memory-size 8G\n high-water-disk-pct 60\n", "device {\n device /dev/sdb\n"+
				" write-block-size 4M\n post-write-queue 512\n min-avail-pct 6\n max-used-pct 80\n}")),
			"6.4.0",
			"7.1.0",
			map[string]string{
				"namespaces.{test}.memory-size":         "It limited the memory of the indexes, and",
				"namespaces.{test}.high-water-disk-pct": "Use evict-used-pct in " + storage + " instead, with the same value.",
				storage + ".write-block-size":           "Remove it, and set flush-size in storage-engine to 4M",
				storage + ".post-write-queue":           "Set post-write-cache to 2G instead, for 512 blocks of 4M. It is for each device, in whole blocks of 8M.",
				storage + ".min-avail-pct":              "Rename it to stop-writes-avail-pct.",
				storage + ".max-used-pct":               "Rename it to stop-writes-used-pct.",
			},
			map[string]string{
				"namespaces.{test}.max-record-size": "The most for a record was 4M before. To keep that, set it to 4M.",
			},
		},
		{
			"larger blocks without a queue",
			confText("", "", namespace("", "device {\n device /dev/sdb\n write-block-size 4M\n}")),
			"7.0.0",
			"7.2.0",
			map[string]string{storage + ".write-block-size": "set flush-size in storage-engine to 4M"},
			map[string]string{
				"namespaces.{test}.max-record-size": "set it to 4M",
				storage + ".post-write-cache":       "256 blocks of 4M. To keep that, set it to 1G.",
			},
		},
		{
			"nothing differs",
			confText(
				"",
				"",
				namespace("", "device {\n device /dev/sdb\n write-block-size 1M\n post-write-queue 256\n}"),
			),
			"7.0.0",
			"7.1.0",
			map[string]string{
				storage + ".write-block-size": "Remove it",
				storage + ".post-write-queue": "Remove it",
			},
			nil,
		},
		{
			"without write-block-size",
			confText("", "", namespace("", "device {\n device /dev/sdb\n}")),
			"7.0.0",
			"8.2.1",
			nil,
			map[string]string{"mod-lua.allow-unsafe-lua": "It is false by default from 8.2.0 on"},
		},
		{
			"small blocks",
			confText("", "", namespace("", "device {\n device /dev/sdb\n write-block-size 1K\n}")),
			"7.0.0",
			"7.1.0",
			map[string]string{
				storage + ".write-block-size": "set flush-size in storage-engine to 4K, which is the least",
			},
			map[string]string{
				"namespaces.{test}.max-record-size": "was 1K before", storage + ".post-write-cache": "set it to 8M",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := report(t, tt.text, asconfig.AeroConfig, tt.from, tt.to)

			for _, list := range []struct {
				want  map[string]string
				items []Item
			}{{tt.refused, got.Refused}, {tt.changed, got.Changed}} {
				want := make([]string, 0, len(list.want))
				for path := range list.want {
					want = append(want, path)
				}

				assert.ElementsMatch(t, want, paths(list.items))

				for path, text := range list.want {
					if item := find(list.items, path); item != nil {
						assert.Contains(t, strings.Join(item.Text, "\n"), text)
					}
				}
			}

			assert.Equal(t, len(tt.refused) == 0, got.Clean())
		})
	}
}

// TestRecordSize has every storage, without max-record-size and with 0, which has
// another meaning in 7.1, and isn't accepted from 8.0 on.
func TestRecordSize(t *testing.T) {
	const path = "namespaces.{test}.max-record-size"

	device := "device {\n device /dev/sdb\n write-block-size 2M\n}"
	pmem := "pmem {\n file /a.dat\n filesize 1G\n}"
	memory := "memory {\n data-size 1G\n}"

	tests := []struct {
		name, storage, setting, from, to string
		refused, changed                 string
	}{
		{"device, not set", device, "", "7.0.0", "7.1.0", "", "set it to 2M"},
		{"device, 0, to 7.1", device, " max-record-size 0\n", "7.0.0", "7.1.0", "", "0 means 8M from 7.1.0 on."},
		{"device, 0, to 8.0", device, " max-record-size 0\n", "7.0.0", "8.0.0", "Set it to 2M", ""},
		{"pmem, not set", pmem, "", "7.0.0", "7.1.0", "", "set it to 8M"},
		{"pmem, 0, to 7.1", pmem, " max-record-size 0\n", "7.0.0", "7.1.0", "", ""},
		{"pmem, 0, to 8.0", pmem, " max-record-size 0\n", "7.0.0", "8.0.0", "Set it to 8M", ""},
		{"memory, not set", memory, "", "7.0.0", "7.1.0", "", "The most for a record was 8M before."},
		{"memory, 0, to 8.0", memory, " max-record-size 0\n", "7.0.0", "8.0.0", "Set it to 8M", ""},
		{"memory of 6.4, not set", "memory", " memory-size 1G\n", "6.4.0", "7.1.0", "", "There was no limit before"},
		{"set", device, " max-record-size 512K\n", "7.0.0", "8.2.1", "", ""},
		{"past the change", memory, "", "7.1.0", "8.2.1", "", ""},
		{
			"0 since 7.1, to 8.0",
			device,
			" max-record-size 0\n",
			"7.1.0",
			"8.0.0",
			"The most for a record was 8M before. Set it to 8M",
			"",
		},
		{"0 since 7.1, to 7.2", device, " max-record-size 0\n", "7.1.0", "7.2.0", "", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := report(t, confText("", "", namespace(tt.setting, tt.storage)), asconfig.AeroConfig, tt.from, tt.to)

			for _, list := range []struct {
				want  string
				items []Item
			}{{tt.refused, got.Refused}, {tt.changed, got.Changed}} {
				item := find(list.items, path)
				if list.want == "" {
					assert.Nil(t, item)
					continue
				}

				require.NotNil(t, item)
				assert.Contains(t, strings.Join(item.Text, "\n"), list.want)
			}
		})
	}
}

func TestOtherRules(t *testing.T) {
	disk := namespace("", "device {\n device /dev/sdb\n}")
	service := func(settings string) string {
		return strings.Replace(confText("", "", disk), " address any\n port 3000\n", " port 3000\n"+settings, 1)
	}

	tests := []struct {
		name, text, from, to string
		items                func(*Report) []Item
		path, value, want    string
	}{
		{
			"long cluster name", strings.Replace(confText("", "", namespace(" memory-size 1G\n", "memory")), "prod",
				strings.Repeat("x", 64), 1), "6.4.0", "7.0.0",
			func(r *Report) []Item { return r.Refused }, "service.cluster-name", "", "It has 64 bytes. The most is 63",
		},
		{
			"cipher suite",
			confText("", " tls a {\n cipher-suite ALL:!TLS_CHACHA20_POLY1305_SHA256\n }\n", disk),
			"8.2.0",
			"8.2.1",
			func(r *Report) []Item { return r.Refused },
			"network.tls.{a}.cipher-suite",
			"",
			"TLS 1.3 suites",
		},
		{
			"yes",
			confText("", "", namespace(" disallow-null-setname yes\n", "device {\n device /dev/sdb\n}")),
			"7.1.0",
			"7.2.0",
			func(r *Report) []Item { return r.Refused },
			"namespaces.{test}.disallow-null-setname",
			"yes",
			"Use true or false.",
		},
		{
			"off",
			confText("", "", namespace(" memory-size 1G\n high-water-memory-pct 0\n", "device {\n device /dev/sdb\n}")),
			"6.4.0",
			"7.0.0",
			func(r *Report) []Item { return r.Refused },
			"namespaces.{test}.high-water-memory-pct",
			"0",
			"Remove it: with 0, it isn't used.",
		},
		{
			"limit", confText(" info-threads 300\n", "", disk), "7.1.0", "8.2.1",
			func(r *Report) []Item { return r.Refused }, "service.info-threads", "300", "The most is 256.",
		},
		{
			"unknown", confText(" info-thread 3\n", "", disk), "7.1.0", "8.2.1",
			func(r *Report) []Item { return r.Refused }, "service.info-thread", "",
			"Version 8.2.1 doesn't have it, and neither does 7.1.0. Hint: did you mean info-threads?.",
		},
		{
			"default", confText("", "", disk), "8.1.2", "8.2.0",
			func(r *Report) []Item { return r.Changed }, "mod-lua.allow-unsafe-lua", "",
			"It isn't set. Its default was true, and is false from 8.2.0 on.",
		},
		{
			"old default in the file",
			confText("", "", disk+"mod-lua {\n allow-unsafe-lua true\n}\n"),
			"8.1.2",
			"8.2.0",
			func(r *Report) []Item { return r.Changed },
			"mod-lua.allow-unsafe-lua",
			"true",
			"This was the default. It is false from 8.2.0 on.",
		},
		{
			"default of a renamed parameter",
			confText("", "", namespace(" memory-size 1G\n", "device {\n device /dev/sdb\n}")),
			"4.8.0",
			"7.0.0",
			func(r *Report) []Item { return r.Changed },
			"namespaces.{test}.high-water-disk-pct",
			"",
			"its default was 50. Its replacement, evict-used-pct, has the default 0.",
		},
		{
			"access address", service(" access-address 10.0.0.1\n tls-port 4333\n tls-name a\n"), "8.0.0", "8.1.0",
			func(r *Report) []Item { return r.Changed }, "network.service.tls-access-address", "",
			"clients with TLS got the same addresses as the others, from access-address.",
		},
		{
			"no address",
			service(""),
			"8.0.0",
			"8.1.0",
			func(r *Report) []Item { return r.Deprecated },
			"network.service.address",
			"",
			"It isn't set, which means any.",
		},
		{
			"deprecated", confText(" user aerospike\n", "", disk), "8.0.0", "8.2.1",
			func(r *Report) []Item { return r.Deprecated }, "service.user", "", "Deprecated in 8.1.0.",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := report(t, tt.text, asconfig.AeroConfig, tt.from, tt.to)
			item := find(tt.items(got), tt.path)
			require.NotNil(t, item, got.String())
			assert.Equal(t, tt.value, item.Value)
			assert.Contains(t, strings.Join(item.Text, "\n"), tt.want)
		})
	}
}

// TestStartupChecks has what the server refuses after it has read the file, and the
// schemas accept.
func TestStartupChecks(t *testing.T) {
	disk := namespace("", "device {\n device /dev/sdb\n}")
	tls := func(settings string) string { return confText("", " tls a {\n"+settings+" }\n", disk) }
	flash := " memory-size 1G\n index-type flash {\n mount /mnt\n mounts-size-limit 4G\n }\n"

	tests := []struct {
		name, text, from, to, path, want string
	}{
		{
			"commit-to-device in memory",
			confText("", "", namespace("", "memory {\n data-size 1G\n commit-to-device true\n}")),
			"7.0.0",
			"7.1.0",
			"namespaces.{test}.storage-engine.commit-to-device",
			"Remove it.",
		},
		{
			"commit-to-device with files",
			confText("", "", namespace("", "memory {\n file /a.dat\n filesize 1G\n commit-to-device true\n}")),
			"7.0.0", "7.1.0", "namespaces.{test}.storage-engine.commit-to-device", "",
		},
		{
			"index on flash, data in memory",
			confText("", "", namespace(flash, "device {\n device /dev/sdb\n data-in-memory true\n}")),
			"6.4.0", "8.1.2", "namespaces.{test}.index-type", "only for storage-engine device",
		},
		{
			"index on flash, only in memory", confText("", "", namespace(flash, "memory")),
			"6.4.0", "7.0.0", "namespaces.{test}.index-type", "only for storage-engine device",
		},
		{
			"index on flash, data on a device", confText("", "", namespace(flash, "device {\n device /dev/sdb\n}")),
			"6.4.0", "7.0.0", "namespaces.{test}.index-type", "",
		},
		{
			"a certificate without its key",
			tls(" cert-file /a.pem\n"),
			"7.0.0",
			"7.1.0",
			"network.tls.{a}.key-file",
			"with cert-file needs it",
		},
		{
			"a key without its certificate",
			tls(" key-file /a.key\n"),
			"7.0.0",
			"8.2.1",
			"network.tls.{a}.cert-file",
			"with key-file needs it",
		},
		{
			"a key and a certificate",
			tls(" cert-file /a.pem\n key-file /a.key\n"),
			"7.0.0",
			"7.1.0",
			"network.tls.{a}.key-file",
			"",
		},
		{"CAs only", tls(" ca-file /a.pem\n"), "7.0.0", "8.2.1", "network.tls.{a}.ca-file", ""},
		{
			"CAs from a secret",
			tls(" ca-file secrets:tls:ca\n"),
			"8.1.0",
			"8.1.2",
			"network.tls.{a}.ca-file",
			"the name of a file",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			item := find(report(t, tt.text, asconfig.AeroConfig, tt.from, tt.to).Refused, tt.path)
			if tt.want == "" {
				assert.Nil(t, item)
				return
			}

			require.NotNil(t, item)
			assert.Contains(t, item.Text[0], tt.want)
		})
	}
}

// TestAddresses has the ports that listen somewhere else from 8.1.0 on, and the
// addresses that clients no longer get.
func TestAddresses(t *testing.T) {
	config := func(service, heartbeat, fabric string) string {
		return "service {\n cluster-name prod\n}\nlogging {\n console {\n context any info\n }\n}\nnetwork {\n service {\n" + service +
			" }\n heartbeat {\n mode mesh\n" + heartbeat + " }\n fabric {\n" + fabric + " }\n}\n" +
			namespace(
				"",
				"device {\n device /dev/sdb\n}",
			)
	}

	const (
		service   = " address any\n port 3000\n"
		heartbeat = " address any\n port 3002\n"
		fabric    = " address any\n port 3001\n"
		tlsPort   = " tls-name a\n tls-port 4333\n"
	)

	tests := []struct {
		name, text string
		want       map[string]string
	}{
		{"nothing differs", config(service, heartbeat, fabric), nil},
		{"any, with TLS", config(service+tlsPort, heartbeat+tlsPort, fabric+tlsPort), nil},
		{"no address at all", config(" port 3000\n"+tlsPort, " port 3002\n", " port 3001\n"), nil},
		{
			"TLS had the address of the service",
			config(" address 10.0.0.1\n port 3000\n"+tlsPort, heartbeat, fabric),
			map[string]string{
				"network.service.tls-address": "Before, tls-port listened on what address has. From 8.1.0 on, it listens on every",
			},
		},
		{
			"the service had the address of TLS",
			config(" port 3000\n tls-address 10.0.0.1\n"+tlsPort, heartbeat, fabric),
			map[string]string{"network.service.address": "Before, port listened on what tls-address has."},
		},
		{
			"TLS only", config(" address 10.0.0.1\n"+tlsPort, heartbeat, fabric),
			map[string]string{"network.service.tls-address": "it listens on every address of the host"},
		},
		{
			"fabric and heartbeat",
			config(service, " address 10.0.0.1\n port 3002\n"+tlsPort, " address 10.0.0.1\n port 3001\n"+tlsPort),
			map[string]string{
				"network.heartbeat.tls-address": "what address has",
				"network.fabric.tls-address":    "what address has",
			},
		},
		{
			"the heartbeat gets fabric's address",
			config(service, " port 3002\n", " address 10.0.0.1\n port 3001\n"),
			map[string]string{
				"network.heartbeat.address": "Before, port listened on every address of the host. From 8.1.0 on, it listens on " +
					"the address of fabric.",
			},
		},
		{
			"access address", config(service+" access-address 1.2.3.4\n"+tlsPort, heartbeat, fabric),
			map[string]string{"network.service.tls-access-address": "from access-address. From 8.1.0 on, they don't."},
		},
		{
			"access address, TLS on any",
			config(service+" access-address 1.2.3.4\n tls-address any\n"+tlsPort, heartbeat, fabric),
			map[string]string{"network.service.tls-access-address": "clients with TLS"},
		},
		{
			"address, TLS on any",
			config(" address 10.0.0.1\n port 3000\n tls-address any\n"+tlsPort, heartbeat, fabric),
			map[string]string{"network.service.tls-access-address": "from address."},
		},
		{
			"both",
			config(service+" access-address 1.2.3.4\n tls-access-address 1.2.3.4\n"+tlsPort, heartbeat, fabric),
			nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := report(t, tt.text, asconfig.AeroConfig, "8.0.0", "8.1.0")

			want := []string{}
			for path := range tt.want {
				want = append(want, path)
			}

			assert.ElementsMatch(t, want, paths(got.Changed))

			for path, text := range tt.want {
				if item := find(got.Changed, path); item != nil {
					assert.Contains(t, item.Text[0], text)
				}

				assert.Nil(t, find(got.Deprecated, path))
			}
		})
	}
}

func TestMemoryOnly(t *testing.T) {
	const path = "namespaces.{test}.high-water-disk-pct"

	got := report(
		t,
		confText("", "", namespace(" memory-size 1G\n high-water-disk-pct 50\n", "memory")),
		asconfig.AeroConfig,
		"6.4.0",
		"7.0.0",
	)
	item := find(got.Refused, path)
	require.NotNil(t, item)
	assert.Contains(t, item.Text[0], "Remove it. It did nothing in a namespace that is only in memory.")

	// Its default did nothing either.
	got = report(t, confText("", "", namespace(" memory-size 1G\n", "memory")), asconfig.AeroConfig, "4.8.0", "7.0.0")
	assert.Nil(t, find(got.Changed, path))
	require.NotNil(t, find(got.Changed, "namespaces.{test}.high-water-memory-pct"))
	assert.Contains(
		t,
		find(got.Changed, "namespaces.{test}.high-water-memory-pct").Text[0],
		"its default was 60. It was removed in 7.0.0.",
	)
}

func TestNewDefaults(t *testing.T) {
	text := confText("", "", namespace(" memory-size 1G\n", "device {\n device /dev/sdb\n}"))

	got := report(t, text, asconfig.AeroConfig, "6.2.0", "8.2.1").Changed
	for _, path := range []string{
		"mod-lua.allow-unsafe-lua", "namespaces.{test}.storage-engine.stop-writes-used-pct", "namespaces.{test}.stop-writes-sys-memory-pct",
	} {
		assert.NotNil(t, find(got, path), path)
	}

	got = report(t, text, asconfig.AeroConfig, "6.3.0", "8.1.2").Changed
	assert.Nil(t, find(got, "namespaces.{test}.storage-engine.stop-writes-used-pct"))
	assert.Nil(t, find(got, "mod-lua.allow-unsafe-lua"))

	got = report(t, text+"mod-lua {\n allow-unsafe-lua true\n}\n", asconfig.AeroConfig, "7.0.0", "8.2.1").Changed
	assert.Nil(t, find(got, "mod-lua.allow-unsafe-lua"))
}

func TestCachesInWholeBlocks(t *testing.T) {
	tests := []struct{ settings, want string }{
		{
			" write-block-size 128K\n post-write-queue 60\n",
			"Set post-write-cache to 8M instead, for 60 blocks of 128K.",
		},
		{" write-block-size 1M\n post-write-queue 12\n", "Set post-write-cache to 16M instead, for 12 blocks of 1M."},
		{" write-block-size 1M\n post-write-queue 0\n", "Set post-write-cache to 0 instead, for 0 blocks of 1M."},
	}

	for _, tt := range tests {
		got := report(
			t,
			confText("", "", namespace("", "device {\n device /dev/sdb\n"+tt.settings+"}")),
			asconfig.AeroConfig,
			"7.0.0",
			"7.1.0",
		)
		assert.Contains(t, find(got.Refused, "namespaces.{test}.storage-engine.post-write-queue").Text[0], tt.want)
	}
}

const yamlText = `service:
  cluster-name: prod
network:
  service:
    port: 3000
  fabric:
    port: 3001
  heartbeat:
    mode: mesh
    port: 3002
  tls:
    - name: a
      key-file: 12345
      key-file-password: 99887766
namespaces:
  - name: test
    replication-factor: 2
    memory-size: 64G
    storage-engine:
      type: device
      devices: [/dev/sdb]
      write-block-size: "2M"
      post-write-queue: "512"
      encryption-key-file: 55667788
`

// TestYAML has sizes as text, and numbers where the text can be a secret.
func TestYAML(t *testing.T) {
	const storage = "namespaces.{test}.storage-engine."

	got := report(t, yamlText, asconfig.YAML, "6.4.0", "8.1.2")
	assert.Contains(t, find(got.Refused, storage+"write-block-size").Text[0], "flush-size in storage-engine to 2M")
	assert.Contains(
		t,
		find(got.Refused, storage+"post-write-queue").Text[0],
		"Set post-write-cache to 1G instead, for 512 blocks of 2M.",
	)
	assert.Contains(t, find(got.Changed, "namespaces.{test}.max-record-size").Text[1], "set it to 2M")

	for _, secret := range []string{"12345", "99887766", "55667788"} {
		assert.NotContains(t, got.String(), secret)
	}

	got = report(t, strings.Replace(yamlText, `"512"`, `"many"`, 1), asconfig.YAML, "6.4.0", "8.1.2")
	assert.Contains(t, find(got.Refused, storage+"post-write-queue").Text[0], "asconfig can't read its value.")
}

// TestOrder has namespaces of a conf file, which are read in any order.
func TestOrder(t *testing.T) {
	var spaces string
	for _, name := range []string{"d", "b", "a", "c", "e"} {
		spaces += strings.Replace(
			namespace(" memory-size 1G\n", "device {\n device /dev/sd"+name+"\n min-avail-pct 6\n}"),
			"test",
			name,
			1,
		)
	}

	want := report(t, confText("", "", spaces), asconfig.AeroConfig, "6.4.0", "7.0.0")
	assert.True(t, slices.IsSorted(paths(want.Refused)))

	for range 20 {
		assert.Equal(
			t,
			want.String(),
			report(t, confText("", "", spaces), asconfig.AeroConfig, "6.4.0", "7.0.0").String(),
		)
	}
}

func TestProtocols(t *testing.T) {
	for protocols, want := range map[string]string{
		"TLSv1.2,+TLSv1.1": "TLSv1.1 is deprecated", "TLSv1": "TLSv1 is deprecated", "+TLSv1.2": "", "all": "", "TLSv1.2,-TLSv1.1": "",
	} {
		text := confText("", " tls a {\n protocols "+protocols+"\n }\n", namespace("", "device {\n device /dev/sdb\n}"))
		item := find(report(t, text, asconfig.AeroConfig, "8.1.2", "8.2.1").Deprecated, "network.tls.{a}.protocols")

		if want == "" {
			assert.Nil(t, item, protocols)
			continue
		}

		require.NotNil(t, item, protocols)
		assert.Contains(t, item.Text[0], want)
	}
}

// TestOldXDR has a name that the library that reads conf files leaves as it is.
func TestOldXDR(t *testing.T) {
	text := confText(
		"",
		"",
		namespace(" memory-size 1G\n enable-xdr true\n xdr-remote-datacenter a\n", "device {\n device /dev/sdb\n}"),
	)
	item := find(
		report(t, text, asconfig.AeroConfig, "4.9.0", "8.1.2").Refused,
		"namespaces.{test}.xdr-remote-datacenter",
	)
	require.NotNil(t, item)
	assert.Contains(t, item.Text[0], "Removed in 5.0.0.")
}

func TestTasks(t *testing.T) {
	disk := namespace("", "device {\n device /dev/sdb\n}")
	xdr := disk + "xdr {\n dc a {\n node-address-port 10.0.0.1 3000\n namespace test {\n }\n }\n}\n"

	texts := func(r *Report) string {
		var res []string
		for _, item := range r.Tasks {
			res = append(res, item.Text...)
		}

		return strings.Join(res, "\n")
	}

	tests := []struct {
		name, rest, from, to string
		want, unwanted       []string
	}{
		{
			"old",
			disk,
			"4.9.0",
			"8.1.2",
			[]string{
				"a direct upgrade to 8.1.2 only from 7.1.0 and later",
				"a direct upgrade to 7.1.0 only from 6.0.0 and later",
				"a direct upgrade to 6.0.0 only from 5.7.0 and later",
				"Erase each device",
				"more than 63 bytes",
				"Set cluster-name",
				"asvalidation 2.0.0",
			},
			[]string{"5.0.0 only", "AER-6898", "only in memory", "feature-key"},
		},
		{"direct", disk, "7.1.0", "8.1.2", nil, []string{"direct upgrade", "AER-6898", "cluster-name", "5.0.0.3"}},
		{
			"XDR, a hotfix with the defect",
			xdr,
			"7.1.0.14",
			"8.1.2",
			[]string{"7.1.0.14 has the defect AER-6898", "5.0.0.3"},
			nil,
		},
		{"XDR, a hotfix without it", xdr, "7.1.0.13", "8.1.2", nil, []string{"AER-6898"}},
		{"XDR, a hotfix with the fix", xdr, "7.1.0.23", "8.1.2", nil, []string{"AER-6898"}},
		{
			"XDR, a version with it in every release",
			xdr,
			"8.1.1",
			"8.2.0",
			[]string{"8.1.1 has the defect AER-6898"},
			nil,
		},
		{"XDR, a version without it", xdr, "8.1.2", "8.2.0", nil, []string{"AER-6898"}},
		{
			"through 6.0 to 6.3",
			disk,
			"5.7.0",
			"6.4.0",
			[]string{"a direct upgrade to 6.4.0 only from 6.0.0 and later"},
			nil,
		},
		{"XDR, a hotfix not given", xdr, "7.1.0", "8.1.2", []string{"from 7.1.0.14 on have the defect AER-6898"}, nil},
		{"XDR, a line with it to its end", xdr, "7.0.0.26", "8.1.2", []string{"7.0.0.26 has the defect"}, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := texts(report(t, confText("", "", tt.rest), asconfig.AeroConfig, tt.from, tt.to))
			for _, want := range tt.want {
				assert.Contains(t, got, want)
			}

			for _, unwanted := range tt.unwanted {
				assert.NotContains(t, got, unwanted)
			}
		})
	}
}

func TestNotNewer(t *testing.T) {
	schemas, err := param.NewSchemas()
	require.NoError(t, err)

	cfg := parse(t, confText("", "", ""), asconfig.AeroConfig)

	for _, to := range []string{"7.1.0", "7.1.0.27", "7.0.0"} {
		_, err = NewReport(logr.Discard(), schemas, cfg, asconfig.AeroConfig, "7.1.0", to)
		require.ErrorIs(t, err, ErrNotNewer, to)
	}

	_, err = NewReport(logr.Discard(), schemas, cfg, asconfig.AeroConfig, "7.1.0", "99.0.0")
	require.Error(t, err)
}

// checkReport checks a report against the validation of the newer version.
func checkReport(t *testing.T, name string, schemas *param.Schemas, cfg *asconfig.AsConfig, format asconfig.Format,
	from, to string) {
	t.Helper()

	name += " " + from + " to " + to

	got, err := NewReport(logr.Discard(), schemas, cfg, format, from, to)
	require.NoError(t, err, name)

	valid, errs, _ := cfg.IsValid(logr.Discard(), to)
	if got.Clean() {
		assert.True(t, valid, "%s: a clean report for a file that isn't valid", name)
	}

	text := got.String()
	assert.NotContains(t, text, "doesn't know of a replacement", name)
	assert.NotContains(t, text, "neither does", name)
	assert.NotContains(t, text, "%!", name)
	assert.NotContains(t, text, "<nil>", name)
	assert.NotContains(t, text, "map[", name)

	for _, e := range errs {
		if e.ErrType != errNotAllowed {
			continue
		}

		missing := strings.TrimSuffix(strings.TrimPrefix(e.Description, "Additional property "), " is not allowed")
		assert.True(t, slices.ContainsFunc(got.Refused, func(item Item) bool {
			last := item.Path[strings.LastIndex(item.Path, sep)+1:]
			return last == missing || last == asconfig.SingularOf(missing)
		}), "%s: %s isn't in the report", name, missing)
	}
}

// TestSamples makes reports for all sample files, from the oldest version that each is
// valid for.
func TestSamples(t *testing.T) {
	var files []string

	require.NoError(t, filepath.WalkDir("../testdata", func(path string, d fs.DirEntry, err error) error {
		if ext := filepath.Ext(path); err == nil && !d.IsDir() && (ext == ".conf" || ext == ".yaml") {
			files = append(files, path)
		}

		return err
	}))

	var count atomic.Int32

	t.Run("files", func(t *testing.T) {
		for _, file := range files {
			t.Run(file, func(t *testing.T) {
				t.Parallel()

				if testSample(t, file) {
					count.Add(1)
				}
			})
		}
	})

	assert.Greater(t, count.Load(), int32(50))
}

// testSample returns whether the file is valid for a version that isn't the newest.
func testSample(t *testing.T, file string) bool {
	t.Helper()

	// Its catalogs aren't for use at the same time.
	schemas, err := param.NewSchemas()
	require.NoError(t, err)

	format := asconfig.AeroConfig
	if filepath.Ext(file) == ".yaml" {
		format = asconfig.YAML
	}

	src, err := os.ReadFile(file)
	require.NoError(t, err)

	// Some samples aren't valid on purpose.
	cfg, err := asconfig.NewASConfigFromBytes(logr.Discard(), src, format)
	if err != nil {
		return false
	}

	versions := schemas.Versions()
	first := slices.IndexFunc(versions, func(version string) bool {
		valid, _, _ := cfg.IsValid(logr.Discard(), version)
		return valid
	})

	if first < 0 || first == len(versions)-1 {
		return false
	}

	targets := []string{versions[first+1], schemas.Newest()}
	if first < slices.Index(versions, version700) {
		targets = append(targets, version700, version710)
	}

	slices.Sort(targets)

	for _, to := range slices.Compact(targets) {
		checkReport(t, file, schemas, cfg, format, versions[first], to)
	}

	return true
}
