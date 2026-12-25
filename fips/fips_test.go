// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

//go:build unit

package fips

import (
	"crypto/fips140"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const helperEnv = "ASCONFIG_FIPS_TEST_HELPER"

var errRestarted = errors.New("restarted")

// fakeHost is a host whose restart records the environment it was given.
type fakeHost struct {
	flag      string
	flagErr   error
	enabled   bool
	version   string
	env       []string
	restarted []string
	warnings  []string
}

func (f *fakeHost) follow() error {
	return followHost(host{
		readFlag: func() ([]byte, error) { return []byte(f.flag), f.flagErr },
		enabled:  func() bool { return f.enabled },
		version:  func() string { return f.version },
		environ:  func() []string { return f.env },
		restart: func(env []string) error {
			f.restarted = env
			return errRestarted
		},
	}, func(args ...any) { f.warnings = append(f.warnings, fmt.Sprint(args...)) })
}

func TestFollowHostNotInFIPSMode(t *testing.T) {
	for name, h := range map[string]*fakeHost{
		"flag is 0":            {flag: "0\n"},
		"flag is empty":        {flag: ""},
		"flag is unknown":      {flag: "2\n"},
		"kernel has no flag":   {flagErr: fs.ErrNotExist},
		"user turned FIPS on":  {flag: "0\n", enabled: true, version: "latest", env: []string{"GODEBUG=fips140=on"}},
		"user turned FIPS off": {flag: "0\n", env: []string{"GODEBUG=fips140=off"}},
	} {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, h.follow())
			assert.Nil(t, h.restarted)
			assert.Empty(t, h.warnings)
		})
	}
}

func TestFollowHostRestartsInFIPSMode(t *testing.T) {
	tests := map[string]struct {
		env     []string
		want    []string
		warning string
	}{
		"no GODEBUG": {
			env:  []string{"HOME=/root"},
			want: []string{"HOME=/root", "GODEBUG=fips140=on"},
		},
		"other GODEBUG settings are kept": {
			env:  []string{"GODEBUG=http2client=0,madvdontneed=1", "HOME=/root"},
			want: []string{"HOME=/root", "GODEBUG=http2client=0,madvdontneed=1,fips140=on"},
		},
		"fips140=off is overridden, and said so": {
			env:     []string{"GODEBUG=fips140=off,http2client=0"},
			want:    []string{"GODEBUG=http2client=0,fips140=on"},
			warning: "fips140=off",
		},
		"an unknown fips140 value is overridden, and said so": {
			env:     []string{"GODEBUG=fips140=maybe"},
			want:    []string{"GODEBUG=fips140=on"},
			warning: "fips140=maybe",
		},
		"the last fips140 value counts": {
			env:     []string{"GODEBUG=fips140=on,fips140=off"},
			want:    []string{"GODEBUG=fips140=on"},
			warning: "fips140=off",
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			h := &fakeHost{flag: "1\n", env: tc.env}

			require.ErrorIs(t, h.follow(), errRestarted)
			assert.Equal(t, tc.want, h.restarted)

			if tc.warning == "" {
				assert.Empty(t, h.warnings)
				return
			}

			require.Len(t, h.warnings, 1)
			assert.Contains(t, h.warnings[0], tc.warning)
		})
	}
}

func TestFollowHostAlreadyInFIPSMode(t *testing.T) {
	h := &fakeHost{flag: "1\n", enabled: true, version: "v1.0.0", env: []string{"GODEBUG=fips140=only"}}

	require.NoError(t, h.follow())
	assert.Nil(t, h.restarted)
	assert.Empty(t, h.warnings)
}

func TestFollowHostWarnsWithoutValidatedModule(t *testing.T) {
	h := &fakeHost{flag: "1\n", enabled: true, version: "latest", env: []string{"GODEBUG=fips140=on"}}

	require.NoError(t, h.follow())
	require.Len(t, h.warnings, 1)
	assert.Contains(t, h.warnings[0], "validated")
}

// A restart that did not turn FIPS mode on must stop, not restart forever or go
// on without it.
func TestFollowHostStopsWhenFIPSModeStaysOff(t *testing.T) {
	for _, value := range []string{"on", "only", "debug"} {
		h := &fakeHost{flag: "1\n", env: []string{"GODEBUG=fips140=" + value}}

		require.ErrorIs(t, h.follow(), errStillOff, value)
		assert.Nil(t, h.restarted, value)
	}
}

func TestFollowHostReportsUnreadableFlag(t *testing.T) {
	h := &fakeHost{flagErr: fs.ErrPermission}

	err := h.follow()
	require.ErrorIs(t, err, errHostFlag)
	require.ErrorIs(t, err, fs.ErrPermission)
	assert.Nil(t, h.restarted)
}

func TestStatus(t *testing.T) {
	assert.Equal(t, "FIPS 140-3 mode on (Go Cryptographic Module v1.0.0)", status(true, "v1.0.0"))
	assert.Equal(t, "FIPS 140-3 mode off (Go Cryptographic Module v1.0.0)", status(false, "v1.0.0"))
	assert.Equal(t, "FIPS 140-3 mode off (no validated Go Cryptographic Module)", status(false, "latest"))
}

// TestRestart restarts a real process, and checks that it comes back once, in
// FIPS mode, with its arguments and the rest of its environment.
func TestRestart(t *testing.T) {
	if os.Getenv(helperEnv) != "" {
		err := followHost(host{
			readFlag: func() ([]byte, error) { return []byte("1\n"), nil },
			enabled:  fips140.Enabled,
			version:  func() string { return "v1.0.0" },
			environ:  os.Environ,
			restart:  restart,
		}, func(args ...any) { fmt.Println(append([]any{"WARN"}, args...)...) })
		fmt.Printf("RESULT err=%v enabled=%v godebug=%s args=%d\n",
			err, fips140.Enabled(), os.Getenv("GODEBUG"), len(os.Args))

		return
	}

	env := slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "GODEBUG=") })

	for name, godebug := range map[string]string{"unset": "", "off": "fips140=off", "other": "http2client=0"} {
		t.Run(name, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestRestart$", "-test.v=false")
			cmd.Env = append(slices.Clone(env), helperEnv+"=1")

			if godebug != "" {
				cmd.Env = append(cmd.Env, "GODEBUG="+godebug)
			}

			out, err := cmd.CombinedOutput()
			require.NoError(t, err, string(out))

			want := "GODEBUG=fips140=on"
			if godebug == "http2client=0" {
				want = "GODEBUG=http2client=0,fips140=on"
			}

			assert.Contains(t, string(out),
				"RESULT err=<nil> enabled=true godebug="+strings.TrimPrefix(want, "GODEBUG=")+" args=3")
			assert.Equal(t, 1, strings.Count(string(out), "RESULT"), string(out))
			assert.Equal(t, godebug == "fips140=off", strings.Contains(string(out), "WARN"), string(out))
		})
	}
}
