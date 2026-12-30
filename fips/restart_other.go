// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

//go:build !unix

package fips

import "errors"

func restart([]string) error {
	return errors.ErrUnsupported
}
