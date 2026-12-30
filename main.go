// Copyright 2023 Aerospike
// SPDX-License-Identifier: Apache-2.0

// Release builds have the CMVP-validated Go Cryptographic Module (GOFIPS140 in the
// Makefile), and GOFIPS140 alone turns FIPS 140-3 mode on by default. Keep it off:
// it refuses logins that work on other hosts. On a host in FIPS mode, fips.FollowHost
// turns it on with GODEBUG=fips140=on, which overrides this default.
//go:debug fips140=off

package main

import (
	"os"

	"github.com/aerospike/asconfig/cmd"
)

func main() {
	if err := cmd.Execute(); err != nil {
		os.Exit(1)
	}
}
