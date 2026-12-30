// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

//go:build unix

package fips

import (
	"os"
	"syscall"
)

// restart replaces the process with a new run of the same command under env.
func restart(env []string) error {
	path, err := os.Executable()
	if err != nil {
		return err
	}

	return syscall.Exec(path, os.Args, env) //nolint:gosec // It runs this same executable.
}
