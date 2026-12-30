// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

//go:build unit

package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/aerospike/asconfig/conf"
	"github.com/aerospike/asconfig/edit"
	"github.com/aerospike/asconfig/param"
)

func runListCmd(t *testing.T, args ...string) (string, error) {
	t.Helper()
	require.NoError(t, InitializeGlobals())

	var out bytes.Buffer

	cmd := newListCmd()
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(append([]string{"parameters"}, args...))

	err := cmd.Execute()

	return out.String(), err
}

func TestListParameters(t *testing.T) {
	out, err := runListCmd(t, "sindex-builder-threads")
	require.NoError(t, err)
	assert.Equal(t, "service.sindex-builder-threads\n", out)

	out, err = runListCmd(t, "port", "-a", "8.2.1.3")
	require.NoError(t, err)
	assert.Equal(t, "network.admin.port\nnetwork.fabric.port\nnetwork.heartbeat.port\nnetwork.service.port\n", out)

	out, err = runListCmd(t, "-a", "8.2.1")
	require.NoError(t, err)
	assert.Greater(t, strings.Count(out, "\n"), 300)
	assert.Contains(t, out, "\nxdr.src-id\n")
}

func TestListParametersVerbose(t *testing.T) {
	out, err := runListCmd(t, "namespaces.storage-engine.flush-size", "-v", "-a", "8.2.1")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(out, `Aerospike server version: 8.2.1

namespaces.storage-engine.flush-size
     → In a .conf file: namespace <name> { storage-engine memory|device { flush-size
     → Type: integer
     → Default: 1048576
     → Range: 4096 to 8388608
     → Dynamic: Yes
     → Enterprise Edition Only: No
     → Specifies the size of write units`), out)
	assert.True(t, strings.HasSuffix(out,
		"\n     → https://aerospike.com/docs/database/reference/config/#namespace__flush-size\n"), out)

	for args, want := range map[string]string{
		"logging.query":              "In a .conf file: logging { <log> { context query\n",
		"logging.facility":           "In a .conf file: logging { <log> { facility\n",
		"network.service.addresses":  "In a .conf file: network { service { address\n",
		"tls-authenticate-client":    "Type: string or array\n",
		"conflict-resolution-policy": "Allowed values: generation, last-update-time\n",
	} {
		out, err = runListCmd(t, args, "-v", "-a", "8.2.1")
		require.NoError(t, err)
		assert.Contains(t, out, want)
	}
}

func TestListParametersSaysWhatTheTextDescribes(t *testing.T) {
	const note = "The descriptions are those of the current release.\n"

	out, err := runListCmd(t, "proto-fd-max", "-v", "-a", "7.0.0")
	require.NoError(t, err)
	assert.Contains(t, out, note)

	out, err = runListCmd(t, "proto-fd-max", "-v", "-a", "7.1.0.27")
	require.NoError(t, err)
	assert.NotContains(t, out, note)
}

func TestListParametersErrors(t *testing.T) {
	_, err := runListCmd(t, "write-block-size", "-a", "8.2.1")
	require.ErrorIs(t, err, errUnknownParameter)
	require.EqualError(t, err, "unknown parameter in version 8.2.1: write-block-size: removed in 7.1.0")

	_, err = runListCmd(t, "nonsense", "-a", "8.2.1")
	require.EqualError(t, err, "unknown parameter in version 8.2.1: nonsense")

	_, err = runListCmd(t, "port", "-a", "99.0.0")
	require.ErrorIs(t, err, param.ErrUnsupportedVersion)

	_, err = runListCmd(t, "port", "-a", "new")
	require.ErrorIs(t, err, errInvalidAerospikeVersion)

	_, err = runListCmd(t, "port", "address")
	require.Error(t, err)
}

const updateSrc = `# notes
service {
	cluster-name c # name
}
network {
	service {
		port 3000
	}
	heartbeat {
		mode mesh
		port 3002
	}
	fabric {
		port 3001
	}
}
namespace test {
	replication-factor 2
	storage-engine memory {
		data-size 1G
	}
}
`

func runUpdateCmd(t *testing.T, args ...string) (string, error) {
	t.Helper()
	require.NoError(t, InitializeGlobals())

	var out bytes.Buffer

	cmd := newUpdateCmd()
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)

	err := cmd.Execute()

	return out.String(), err
}

func writeSource(t *testing.T, name, src string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(path, []byte(src), 0o600))

	return path
}

func readFile(t *testing.T, path string) string {
	t.Helper()

	got, err := os.ReadFile(path)
	require.NoError(t, err)

	return string(got)
}

func TestUpdate(t *testing.T) {
	src := writeSource(t, "a.conf", updateSrc)
	out := filepath.Join(t.TempDir(), "out.conf")

	_, err := runUpdateCmd(t, "-a", "8.2.1", "--set", "cluster-name=d",
		"--set", "namespaces.{test}.storage-engine.flush-size=1M", src, "-o", out)
	require.NoError(t, err)

	want := strings.Replace(updateSrc, "cluster-name c #", "cluster-name d #", 1)
	want = strings.Replace(want, "data-size 1G\n", "data-size 1G\n\t\tflush-size 1M\n", 1)
	assert.Equal(t, want, readFile(t, out))
	assert.Equal(t, updateSrc, readFile(t, src))

	// In place.
	_, err = runUpdateCmd(t, "-a", "8.2.1", "--set", "cluster-name=d", src, "-o", src)
	require.NoError(t, err)
	assert.Contains(t, readFile(t, src), "cluster-name d # name\n")

	// The name of the input, in a directory.
	dir := t.TempDir()
	_, err = runUpdateCmd(t, "-a", "8.2.1", "--set", "cluster-name=e", src, "-o", dir)
	require.NoError(t, err)
	assert.Contains(t, readFile(t, filepath.Join(dir, "a.conf")), "cluster-name e # name\n")
}

func TestUpdateWritesNothingAfterAnError(t *testing.T) {
	src := writeSource(t, "a.conf", updateSrc)

	out, err := runUpdateCmd(t, "-a", "8.2.1", "--set", "sindex-builder-threads=99", src, "-o", src)
	require.ErrorIs(t, err, conf.ErrConfigValidation)
	assert.Contains(t, out, "context: service.sindex-builder-threads\n")
	assert.Equal(t, updateSrc, readFile(t, src))

	_, err = runUpdateCmd(t, "-a", "8.2.1", "--set", "cluster-name=d", "--set", "nonsense=1", src, "-o", src)
	require.ErrorIs(t, err, edit.ErrSetting)
	assert.Equal(t, updateSrc, readFile(t, src))

	// Without the validation.
	_, err = runUpdateCmd(t, "--force", "--set", "sindex-builder-threads=99", src, "-o", src)
	require.NoError(t, err)
	assert.Contains(t, readFile(t, src), "sindex-builder-threads 99\n")
}

func TestUpdateVersion(t *testing.T) {
	src := writeSource(t, "a.conf", updateSrc)
	_, err := runUpdateCmd(t, "--set", "cluster-name=d", src, "-o", src)
	require.ErrorIs(t, err, errMissingAerospikeVersion)

	const metadata = "# *** Aerospike Metadata Generated by Asconfig ***\n# aerospike-server-version: 8.2.1\n" +
		"# *** End Aerospike Metadata ***\n"

	src = writeSource(t, "a.conf", metadata+updateSrc)
	_, err = runUpdateCmd(t, "--set", "cluster-name=d", src, "-o", src)
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(readFile(t, src), metadata))

	// The option goes before the metadata, which stays.
	_, err = runUpdateCmd(t, "-a", "7.0.0", "--set", "namespaces.{test}.storage-engine.flush-size=1M", src)
	require.ErrorContains(t, err, "added in 7.1.0")
}

func TestUpdateArguments(t *testing.T) {
	src := writeSource(t, "a.conf", updateSrc)

	_, err := runUpdateCmd(t, "-a", "8.2.1", src)
	require.ErrorIs(t, err, errNoSettings)

	_, err = runUpdateCmd(t, "-a", "8.2.1", "--set", "cluster-name=d", src, src)
	require.ErrorIs(t, err, errTooManyArguments)

	_, err = runUpdateCmd(t, "-a", "99.0.0", "--set", "cluster-name=d", src)
	require.ErrorIs(t, err, param.ErrUnsupportedVersion)

	_, err = runUpdateCmd(t, "-a", "8.2.1", "--set", "cluster-name=d", filepath.Join(t.TempDir(), "none.conf"))
	require.ErrorIs(t, err, os.ErrNotExist)

	_, err = runUpdateCmd(t, "-a", "8.2.1", "-F", "json", "--set", "cluster-name=d", src)
	require.Error(t, err)

	// The format can be given for a file without an extension.
	yaml := writeSource(t, "a", "service:\n  cluster-name: c # name\n")
	_, err = runUpdateCmd(t, "--force", "-F", "yaml", "--set", "cluster-name=d", yaml, "-o", yaml)
	require.NoError(t, err)
	assert.Equal(t, "service:\n  cluster-name: d # name\n", readFile(t, yaml))
}
