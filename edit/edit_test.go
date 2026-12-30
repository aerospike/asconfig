// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

//go:build unit

package edit

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/aerospike/aerospike-management-lib/asconfig"
	"github.com/go-logr/logr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/aerospike/asconfig/param"
)

func newTestEditor(t *testing.T, version string) *Editor {
	t.Helper()

	schemas, err := param.NewSchemas()
	require.NoError(t, err)

	catalog, err := schemas.Catalog(version)
	require.NoError(t, err)

	return NewEditor(schemas, catalog, logr.Discard())
}

const testConf = `# my notes
service {
	cluster-name c1
	proto-fd-max 15000   # keep this
	# the end
}

logging {
	console {
		context any info
	}
	file /var/log/a.log {
		context any info
	}
}
network {
	service {
		address any
		port 3000
	}
}
namespace test {
	replication-factor 2
	storage-engine device {
		file /opt/a.dat
		filesize 4G	# big
	}
	set s1 {
	}
}
namespace my.ns {
	enable-benchmarks-read
	storage-engine memory {
		data-size 1G
	}
}
`

const testYAML = `# my notes
service:
  cluster-name: "c1"  # name
  proto-fd-max: 15000 # keep this

logging:
  - name: console
    any: info
network:
  # for clients
  service:
    addresses: [any]
    port: 3000
  heartbeat: {mode: mesh, port: 3002}
security: {}  # on
namespaces:
  - name: test
    replication-factor: 2
    storage-engine:
      type: device
      files:
        - /opt/a.dat
      filesize: 4294967296
    sets:
    - name: s1

  - name: 'my.ns'
    default-ttl:
      1
    allow-ttl-without-nsup:
    conflict-resolution-policy: 'gene''ration'
    storage-engine:
      type: memory
      data-size: 1073741824
mod-lua:
`

// want has old and new pairs, which are the only differences.
func TestSet(t *testing.T) {
	tests := []struct {
		name, src string
		format    asconfig.Format
		settings  []string
		want      []string
	}{
		{"replace, with a comment", testConf, asconfig.AeroConfig, []string{"service.proto-fd-max=20000"},
			[]string{"proto-fd-max 15000   #", "proto-fd-max 20000   #"}},
		{"name alone", testConf, asconfig.AeroConfig, []string{"proto-fd-max=20000"},
			[]string{"proto-fd-max 15000   #", "proto-fd-max 20000   #"}},
		{"add after the last setting", testConf, asconfig.AeroConfig, []string{"sindex-builder-threads=5"},
			[]string{"# keep this\n", "# keep this\n\tsindex-builder-threads 5\n"}},
		{"units stay", testConf, asconfig.AeroConfig, []string{"namespaces.{test}.storage-engine.filesize=8G"},
			[]string{"filesize 4G\t#", "filesize 8G\t#"}},
		{"singular path", testConf, asconfig.AeroConfig, []string{"namespace.{test}.replication-factor=3"},
			[]string{"replication-factor 2", "replication-factor 3"}},
		{"empty section", testConf, asconfig.AeroConfig, []string{"namespaces.{test}.sets.{s1}.default-ttl=1D"},
			[]string{"set s1 {\n", "set s1 {\n\t\tdefault-ttl 1D\n"}},
		{"without a value", testConf, asconfig.AeroConfig, []string{"namespaces.{my.ns}.enable-benchmarks-read=false"},
			[]string{"enable-benchmarks-read\n", "enable-benchmarks-read false\n"}},
		{"logging context", testConf, asconfig.AeroConfig,
			[]string{"logging.{console}.any=debug", "logging.{/var/log/a.log}.query=detail"},
			[]string{
				"console {\n\t\tcontext any info", "console {\n\t\tcontext any debug",
				"a.log {\n\t\tcontext any info\n", "a.log {\n\t\tcontext any info\n\t\tcontext query detail\n",
			}},
		{"new sections", testConf, asconfig.AeroConfig,
			[]string{"security.log.report-violation=true", "security.enable-quotas=true", "network.admin.port=3008"},
			[]string{
				"\t\tport 3000\n\t}\n", "\t\tport 3000\n\t}\n\n\tadmin {\n\t\tport 3008\n\t}\n",
				"data-size 1G\n\t}\n}\n", "data-size 1G\n\t}\n}\n\nsecurity {\n\tenable-quotas true\n" +
					"\tlog {\n\t\treport-violation true\n\t}\n}\n",
			}},
		{"one value of a list", testConf, asconfig.AeroConfig, []string{"network.service.tls-authenticate-client=foo"},
			[]string{"port 3000\n", "port 3000\n\t\ttls-authenticate-client foo\n"}},
		{"name with a brace", "namespace a}b {\n\treplication-factor 1\n}\n", asconfig.AeroConfig,
			[]string{"namespaces.{a}b}.replication-factor=2"}, []string{"factor 1", "factor 2"}},
		{"more than one word", testConf, asconfig.AeroConfig, []string{"secrets-address-port=1.1.1.1:3005"},
			[]string{"# keep this\n", "# keep this\n\tsecrets-address-port 1.1.1.1 3005\n"}},
		{"value with braces", testConf + "security {\n\tldap {\n\t}\n}\n", asconfig.AeroConfig,
			[]string{"user-dn-pattern=uid=${un},ou=p"},
			[]string{"ldap {\n", "ldap {\n\t\tuser-dn-pattern uid=${un},ou=p\n"}},
		{"section in two parts", "service {\n  cluster-name a\n}\nservice {\n  proto-fd-max 15000\n}\n",
			asconfig.AeroConfig, []string{"proto-fd-max=20000", "cluster-name=b"},
			[]string{"cluster-name a", "cluster-name b", "15000", "20000"}},
		{"as asconfig writes it", "\nservice {\n    cluster-name    a\n    proto-fd-max    15000\n}\n",
			asconfig.AeroConfig, []string{"sindex-builder-threads=5"},
			[]string{"15000\n", "15000\n    sindex-builder-threads    5\n"}},
		{"name that is a singular too", testConf, asconfig.AeroConfig, []string{"feature-key-file=/a"},
			[]string{"# keep this\n", "# keep this\n\tfeature-key-file /a\n"}},
		{"Windows line ends", "service {\r\n\tcluster-name a # x\r\n}\r\n", asconfig.AeroConfig,
			[]string{"cluster-name=b", "proto-fd-max=20000", "mod-lua.user-path=/a"},
			[]string{"cluster-name a # x\r\n}\r\n", "cluster-name b # x\r\n\tproto-fd-max 20000\r\n}\r\n" +
				"\r\nmod-lua {\r\n\tuser-path /a\r\n}\r\n"}},
		{"no line end at the end", "service {\n\tcluster-name a\n}", asconfig.AeroConfig,
			[]string{"mod-lua.user-path=/a"}, []string{"\n}", "\n}\n\nmod-lua {\n\tuser-path /a\n}\n"}},

		{"yaml: replace", testYAML, asconfig.YAML, []string{"proto-fd-max=20000", "namespaces.{test}.replication-factor=1"},
			[]string{"15000 #", "20000 #", "replication-factor: 2", "replication-factor: 1"}},
		{"yaml: quotes", testYAML, asconfig.YAML,
			[]string{"cluster-name=yes", "namespaces.{my.ns}.conflict-resolution-policy=last-update-time"},
			[]string{`"c1"  #`, `"yes"  #`, "'gene''ration'", "last-update-time"}},
		{"yaml: units", testYAML, asconfig.YAML,
			[]string{"namespaces.{test}.storage-engine.filesize=8G", "namespaces.{test}.storage-engine.flush-size=1M"},
			[]string{"filesize: 4294967296\n", "filesize: 8589934592\n      flush-size: 1048576\n"}},
		{"yaml: add in a list", testYAML, asconfig.YAML,
			[]string{"namespaces.{test}.sets.{s1}.default-ttl=1D", "logging.{console}.query=detail"},
			[]string{"name: s1\n", "name: s1\n      default-ttl: 86400\n", "any: info\n", "any: info\n    query: detail\n"}},
		{"yaml: empty sections", testYAML, asconfig.YAML,
			[]string{"security.enable-quotas=true", "security.log.report-violation=true", "mod-lua.user-path=/a"},
			[]string{
				"security: {}  #", "security:  #", "# on\n", "# on\n  enable-quotas: true\n  log:\n    report-violation: true\n",
				"mod-lua:\n", "mod-lua:\n  user-path: /a\n",
			}},
		{"yaml: new section", testYAML, asconfig.YAML, []string{"network.admin.port=3008", "xdr.src-id=1"},
			[]string{"network:\n", "network:\n  admin:\n    port: 3008\n", "mod-lua:\n", "mod-lua:\nxdr:\n  src-id: 1\n"}},
		{"yaml: without a value", testYAML, asconfig.YAML, []string{"namespaces.{my.ns}.allow-ttl-without-nsup=true"},
			[]string{"nsup:\n", "nsup: true\n"}},
		{"yaml: value in the next line", testYAML, asconfig.YAML, []string{"namespaces.{my.ns}.default-ttl=2"},
			[]string{"default-ttl:\n      1", "default-ttl:\n      2"}},
		{"yaml: one value of a list", testYAML, asconfig.YAML, []string{"network.service.tls-authenticate-client=foo"},
			[]string{"port: 3000\n", "port: 3000\n    tls-authenticate-client: foo\n"}},
		{"yaml: more than one word", testYAML, asconfig.YAML, []string{"secrets-address-port=1.1.1.1:3005"},
			[]string{"# keep this\n", "# keep this\n  secrets-address-port: 1.1.1.1:3005\n"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := tt.src
			for i := 0; i < len(tt.want); i += 2 {
				require.Equal(t, 1, strings.Count(want, tt.want[i]), tt.want[i])
				want = strings.Replace(want, tt.want[i], tt.want[i+1], 1)
			}

			got, err := newTestEditor(t, "8.2.1").Set([]byte(tt.src), tt.format, tt.settings)
			require.NoError(t, err)
			assert.Equal(t, want, string(got))
		})
	}
}

func TestSetErrors(t *testing.T) {
	const twice = "service {\n\tpidfile a\n}\nservice {\n\tpidfile b\n}\n"

	tests := []struct {
		name, src string
		format    asconfig.Format
		setting   string
		want      string
	}{
		{"no value", testConf, asconfig.AeroConfig, "service.port", "--set needs <path>=<value>"},
		{"no path", testConf, asconfig.AeroConfig, "=1", "--set needs <path>=<value>"},
		{"no end of a name", testConf, asconfig.AeroConfig, "namespaces.{test.x=1", "--set needs <path>=<value>"},
		{"empty name", testConf, asconfig.AeroConfig, "namespaces.{}.x=1", "--set needs <path>=<value>"},
		{"only a name", testConf, asconfig.AeroConfig, "{x}=1", "--set needs <path>=<value>"},
		{"only names", testConf, asconfig.AeroConfig, "{x}.{y}=1", "--set needs <path>=<value>"},
		{"named section", testConf, asconfig.AeroConfig, "namespaces.{test}=1", "--set needs <path>=<value>"},
		{"section", testConf, asconfig.AeroConfig, "network.service=1", "it is a section: network.service"},
		{"section's name", testConf, asconfig.AeroConfig, "service=1", "it is a section: service"},
		{"empty value", testConf, asconfig.AeroConfig, "cluster-name=", "the value is empty"},
		{"comment", testConf, asconfig.AeroConfig, "cluster-name=a#b", "a character that isn't allowed"},
		{"line break", testConf, asconfig.AeroConfig, "cluster-name=a\n}", "a character that isn't allowed"},
		{"two words", testConf, asconfig.AeroConfig, "cluster-name=a b", "the value can't be read"},
		{"start of a section", testConf, asconfig.AeroConfig, "cluster-name={", "can't set service.cluster-name"},
		{"not a number", testConf, asconfig.AeroConfig, "proto-fd-max=many", "the value isn't a whole number"},
		{"fraction", testConf, asconfig.AeroConfig, "proto-fd-max=1.5", "the value isn't a whole number"},
		{"not true or false", testConf, asconfig.AeroConfig, "advertise-ipv6=1", "the value isn't true or false"},
		{"list", testConf, asconfig.AeroConfig, "network.service.addresses=1.1.1.1", "more than one value"},
		{"list, singular", testConf, asconfig.AeroConfig, "network.service.address=1.1.1.1", "more than one value"},
		{"which namespace", testConf, asconfig.AeroConfig, "replication-factor=1",
			"say which one: namespaces.{my.ns}.replication-factor, namespaces.{test}.replication-factor"},
		{"which namespace, with a path", testConf, asconfig.AeroConfig, "namespaces.replication-factor=1",
			"say which one: namespaces.{my.ns}.replication-factor, namespaces.{test}.replication-factor"},
		{"name for a plain section", testConf, asconfig.AeroConfig, "network.{x}.service.port=1",
			"say which one: network.service.port"},
		{"which section", testConf, asconfig.AeroConfig, "port=1", "network.fabric.port, network.heartbeat.port"},
		{"which log", testConf, asconfig.AeroConfig, "query=info", "logging.{/var/log/a.log}.query, logging.{console}.query"},
		{"no such namespace", testConf, asconfig.AeroConfig, "namespaces.{foo}.replication-factor=1",
			"namespaces.{foo} isn't in the file"},
		{"no such dc", testConf, asconfig.AeroConfig, "xdr.dcs.{a}.period-ms=1", "xdr.dcs.{a} isn't in the file"},
		{"section needs a type", testConf, asconfig.AeroConfig, "namespaces.{test}.index-type.mounts-budget=1G", "needs a type"},
		{"misplaced", testConf, asconfig.AeroConfig, "namespaces.{test}.proto-fd-max=1", "belongs in service"},
		{"removed", testConf, asconfig.AeroConfig, "write-block-size=1M", "removed in 7.1.0"},
		{"misspelled", testConf, asconfig.AeroConfig, "proto-fd-mx=1", "did you mean proto-fd-max?"},
		{"other case", testConf, asconfig.AeroConfig, "Proto-fd-max=1", "did you mean proto-fd-max?"},
		{"setting is there twice", twice, asconfig.AeroConfig, "pidfile=c", "more than once"},
		{"yaml: flow style", testYAML, asconfig.YAML, "network.heartbeat.port=1",
			"network.heartbeat isn't written in a way that asconfig can change"},
		{"yaml: list with the same name", "service:\n  feature-key-files:\n  - /a\n", asconfig.YAML,
			"feature-key-file=/b", "the file has feature-key-files"},
		{"yaml: old Mac line ends", "service:\r  proto-fd-max: 15000\r", asconfig.YAML, "proto-fd-max=1", "ends of lines"},
		{"yaml: other line ends", "# a\u2028# b\nservice:\n  proto-fd-max: 15000\n", asconfig.YAML,
			"proto-fd-max=1", "ends of lines"},
		{"yaml: block text", "service:\n  cluster-name: |\n    a\n", asconfig.YAML, "cluster-name=b", "its value isn't written"},
		{"yaml: shared section", "service: &a\n  cluster-name: a\nmod-lua:\n", asconfig.YAML, "cluster-name=b", "isn't written"},
		{"yaml: no such namespace", testYAML, asconfig.YAML, "namespaces.{foo}.replication-factor=1", "isn't in the file"},
		{"yaml: end of the document", "service:\n  cluster-name: a\n...\n", asconfig.YAML, "xdr.src-id=1", "something else"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := newTestEditor(t, "8.2.1").Set([]byte(tt.src), tt.format, []string{tt.setting})
			require.ErrorContains(t, err, tt.want)
			assert.Nil(t, got)
		})
	}
}

func TestSetIsAllOrNothing(t *testing.T) {
	editor := newTestEditor(t, "8.2.1")

	got, err := editor.Set([]byte(testConf), asconfig.AeroConfig, []string{"proto-fd-max=20000", "nonsense=1", "port=1"})
	assert.Nil(t, got)
	require.ErrorContains(t, err, "nonsense")
	require.ErrorContains(t, err, "network.service.port")

	_, err = editor.Set([]byte(testConf), asconfig.AeroConfig, []string{"proto-fd-max=1", "service.proto-fd-max=2"})
	require.ErrorContains(t, err, "given more than once")
}

// A value can be a secret.
func TestSetErrorsLeaveOutTheValue(t *testing.T) {
	for _, setting := range []string{
		"service.cluster-name=hunter2 hunter2", "nonsense=hunter2", "proto-fd-max=hunter2", "advertise-ipv6=hunter2",
		"namespaces.{foo}.replication-factor=hunter2", "network.service.addresses=hunter2", "port=hunter2", "cluster-name=hunter2#",
		"cluster-name:hunter2=", "cluster-name hunter2==", "network.tls.{a}.key-file-password:hunter2==",
	} {
		_, err := newTestEditor(t, "8.2.1").Set([]byte(testConf), asconfig.AeroConfig, []string{setting})
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "hunter2")
	}
}

func testValue(p *param.Param) string {
	for _, v := range p.Variants {
		if enum, ok := v.Schema["enum"].([]any); ok {
			return fmt.Sprint(enum[len(enum)-1])
		}

		switch v.Schema["type"] {
		case typeInteger:
			if least, ok := v.Schema["minimum"]; ok {
				return fmt.Sprint(least)
			}

			return "1"
		case typeBoolean:
			return "true"
		}
	}

	return "new-value"
}

// checkOnlyOneLine fails if more than one line was replaced, or lines were added in
// more than one place.
func checkOnlyOneLine(t *testing.T, before, after, name string) {
	t.Helper()

	old, changed := strings.Split(strings.TrimSuffix(before, "\n"), "\n"), strings.Split(strings.TrimSuffix(after, "\n"), "\n")
	for len(old) > 0 && len(changed) > 0 && old[0] == changed[0] {
		old, changed = old[1:], changed[1:]
	}

	for len(old) > 0 && len(changed) > 0 && old[len(old)-1] == changed[len(changed)-1] {
		old, changed = old[:len(old)-1], changed[:len(changed)-1]
	}

	assert.LessOrEqual(t, len(old), 1, name)
	assert.LessOrEqual(t, len(changed), 8, name)
}

// Each parameter is set in every section of the sample configs that can have it.
// Set itself checks that nothing else changes in the config that is read.
func TestSetInSampleConfigs(t *testing.T) {
	const stepSize = 25 // For time. Together, the files have each parameter several times.

	var files []string

	require.NoError(t, filepath.WalkDir("../testdata", func(path string, d fs.DirEntry, err error) error {
		if ext := filepath.Ext(path); !d.IsDir() && (ext == ".conf" || ext == ".yaml") {
			files = append(files, path)
		}

		return err
	}))
	require.NotEmpty(t, files)

	var done atomic.Int64

	t.Run("files", func(t *testing.T) {
		for i, file := range files {
			t.Run(file, func(t *testing.T) {
				t.Parallel()

				format := asconfig.AeroConfig
				if filepath.Ext(file) == ".yaml" {
					format = asconfig.YAML
				}

				src, err := os.ReadFile(file)
				require.NoError(t, err)

				editor := newTestEditor(t, "8.2.1")

				conf, err := editor.parse(src, format)
				if err != nil {
					t.Skip("it can't be read")
				}

				for j, p := range editor.catalog.All() {
					if (i+j)%stepSize != 0 || typesOf(p)[typeArray] {
						continue
					}

					for _, path := range editor.pathsIn(conf, p) {
						got, errSet := editor.Set(src, format, []string{path + "=" + testValue(p)})
						if errSet != nil {
							require.NotErrorIs(t, errSet, errUnexpectedChange, path)
							require.Regexp(t, "isn't in the file|needs a type|more than once|isn't written", errSet.Error())

							continue
						}

						done.Add(1)
						checkOnlyOneLine(t, string(src), string(got), path)
					}
				}
			})
		}
	})

	t.Logf("%d settings in %d files", done.Load(), len(files))
	assert.Greater(t, done.Load(), int64(len(files)))
}
