// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

// Package fips runs asconfig in FIPS 140-3 mode when its host is in FIPS mode.
//
// The mode comes from the Go Cryptographic Module, which reads it once, when
// the process starts. So on a Linux host in FIPS mode, asconfig restarts itself
// once with GODEBUG=fips140=on. It never runs on such a host without it.
package fips

import (
	"crypto/fips140"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"slices"
	"strings"
)

const (
	hostFlagPath   = "/proc/sys/crypto/fips_enabled"
	godebugPrefix  = "GODEBUG="
	settingPrefix  = "fips140="
	settingOn      = settingPrefix + "on"
	unfrozenModule = "latest" // What fips140.Version returns without GOFIPS140.

	notValidated = "This host is in FIPS mode, but this asconfig was built without a validated " +
		"Go Cryptographic Module. Use a released package, or build with make."
)

var (
	errHostFlag = errors.New("unable to tell whether this host is in FIPS mode")
	errStillOff = errors.New("this host is in FIPS mode, but FIPS 140-3 mode did not turn on")
	errRestart  = errors.New("this host is in FIPS mode, but asconfig could not restart in FIPS 140-3 mode")
)

// host is what FollowHost uses of the process and its operating system.
type host struct {
	readFlag func() ([]byte, error)
	enabled  func() bool
	version  func() string
	environ  func() []string
	restart  func(env []string) error
}

// FollowHost turns on FIPS 140-3 mode if the host is in FIPS mode, by
// restarting the process, in which case it does not return. Call it before
// anything that must not run twice.
func FollowHost(warn func(args ...any)) error {
	if runtime.GOOS != "linux" {
		return nil
	}

	return followHost(host{
		readFlag: func() ([]byte, error) { return os.ReadFile(hostFlagPath) },
		enabled:  fips140.Enabled,
		version:  fips140.Version,
		environ:  os.Environ,
		restart:  restart,
	}, warn)
}

// Status says whether FIPS 140-3 mode is on, and names the module.
func Status() string {
	return status(fips140.Enabled(), fips140.Version())
}

func followHost(h host, warn func(args ...any)) error {
	flag, err := h.readFlag()
	if err != nil {
		// A kernel without FIPS support has no flag.
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}

		return fmt.Errorf("%w: %w", errHostFlag, err)
	}

	// The server reads the flag the same way: only 1 is FIPS mode.
	if strings.TrimSpace(string(flag)) != "1" {
		return nil
	}

	if h.enabled() {
		if h.version() == unfrozenModule {
			warn(notValidated)
		}

		return nil
	}

	env, setting := withFIPSMode(h.environ())

	switch setting {
	case "":
	case "on", "only", "debug":
		return errStillOff
	default:
		warn("Ignoring GODEBUG=" + settingPrefix + setting + ": this host is in FIPS mode.")
	}

	if err = h.restart(env); err != nil {
		return fmt.Errorf("%w: %w", errRestart, err)
	}

	return nil
}

// withFIPSMode returns env with GODEBUG turning FIPS 140-3 mode on, and the
// fips140 setting that env had.
func withFIPSMode(env []string) ([]string, string) {
	var godebug, setting string

	// Go reads the first GODEBUG, and in it the last value of a setting.
	if i := slices.IndexFunc(env, isGODEBUG); i >= 0 {
		godebug = strings.TrimPrefix(env[i], godebugPrefix)
	}

	settings := make([]string, 0, strings.Count(godebug, ",")+1)

	for s := range strings.SplitSeq(godebug, ",") {
		if value, ok := strings.CutPrefix(s, settingPrefix); ok {
			setting = value
		} else if s != "" {
			settings = append(settings, s)
		}
	}

	res := slices.DeleteFunc(slices.Clone(env), isGODEBUG)

	return append(res, godebugPrefix+strings.Join(append(settings, settingOn), ",")), setting
}

func isGODEBUG(kv string) bool {
	return strings.HasPrefix(kv, godebugPrefix)
}

func status(enabled bool, version string) string {
	mode, module := "off", "Go Cryptographic Module "+version
	if enabled {
		mode = "on"
	}

	if version == unfrozenModule {
		module = "no validated Go Cryptographic Module"
	}

	return fmt.Sprintf("FIPS 140-3 mode %s (%s)", mode, module)
}
