// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

//go:build unit

package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/aerospike/asconfig/param"
	"github.com/aerospike/asconfig/upgrade"
)

const upgradeSrc = `service {
	cluster-name prod
}
logging {
	console {
		context any info
	}
}
network {
	service {
		address any
		port 3000
	}
	heartbeat {
		mode mesh
		port 3002
	}
	fabric {
		address any
		port 3001
	}
}
namespace test {
	replication-factor 2
	storage-engine device {
		file /a.dat
		filesize 1G
		write-block-size 2M
	}
}
`

func runUpgradeCmd(t *testing.T, args ...string) (string, error) {
	t.Helper()
	require.NoError(t, InitializeGlobals())

	var out bytes.Buffer

	cmd := newUpgradeCmd()
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	cmd.SetArgs(args)
	cmd.SetOut(&out)

	err := cmd.Execute()

	return out.String(), err
}

func TestUpgrade(t *testing.T) {
	src := writeSource(t, "a.conf", upgradeSrc)

	out, err := runUpgradeCmd(t, "--from", "7.0.0", "--to", "7.1.0", src)
	require.ErrorIs(t, err, errUpgradeNeedsChange)
	require.ErrorIs(t, err, ErrSilent)
	assert.Contains(t, out, "Upgrade from 7.0.0 to 7.1.0\n\nTO CHANGE: not valid for 7.1.0 (1)\n\n"+
		"  namespaces.{test}.storage-engine.write-block-size 2M\n     → Removed in 7.1.0. Remove it, and set flush-size in storage-engine to 2M")
	assert.Contains(t, out, "OTHER BEHAVIOR: these have no error (2)\n")
	assert.Equal(t, upgradeSrc, readFile(t, src))

	// Nothing has to change, whatever else there is to know.
	out, err = runUpgradeCmd(t, "--from", "6.4.0", "--to", "7.0.0", src)
	require.NoError(t, err)
	assert.Contains(t, out, "\nNothing has to change in the file.\n")
	assert.Contains(t, out, "BEFORE THE UPGRADE: not in the file")
}

// TestUpgradeVersionInFile has the comments that generate writes.
func TestUpgradeVersionInFile(t *testing.T) {
	metadata, err := genMetaDataText(nil, []byte("# A limitation: none."), map[string]string{
		metaKeyAerospikeVersion: "7.0.0.3",
	})
	require.NoError(t, err)

	src := writeSource(t, "a.conf", string(metadata)+upgradeSrc)

	out, err := runUpgradeCmd(t, "--to", "7.1.0", src)
	require.ErrorIs(t, err, errUpgradeNeedsChange)
	assert.Contains(t, out, "Upgrade from 7.0.0.3 to 7.1.0\n")

	// The option goes before the file.
	out, err = runUpgradeCmd(t, "--from", "7.0.0.26", "--to", "7.1.0", src)
	require.ErrorIs(t, err, errUpgradeNeedsChange)
	assert.Contains(t, out, "Upgrade from 7.0.0.26 to 7.1.0\n")
}

func TestUpgradeArguments(t *testing.T) {
	src := writeSource(t, "a.conf", upgradeSrc)

	tests := []struct {
		name string
		args []string
		want error
	}{
		{"no --to", []string{"--from", "7.0.0", src}, errNoVersionTo},
		{"no --from", []string{"--to", "7.1.0", src}, errNoVersionFrom},
		{"two files", []string{"--from", "7.0.0", "--to", "7.1.0", src, src}, errTooManyArguments},
		{"unknown version", []string{"--from", "7.0.0", "--to", "99.0.0", src}, param.ErrUnsupportedVersion},
		{"not a version", []string{"--from", "7", "--to", "8.1.0", src}, errInvalidAerospikeVersion},
		{"older", []string{"--from", "8.1.0", "--to", "7.1.0", src}, upgrade.ErrNotNewer},
		{
			"no file",
			[]string{"--from", "7.0.0", "--to", "7.1.0", filepath.Join(t.TempDir(), "none.conf")},
			os.ErrNotExist,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := runUpgradeCmd(t, tt.args...)
			require.ErrorIs(t, err, tt.want)
			assert.Empty(t, out)
		})
	}
}
