// Copyright 2024 Aerospike
// SPDX-License-Identifier: Apache-2.0

package main

type Format string

const (
	Invalid  Format = ""
	YAML     Format = "yaml"
	AsConfig Format = "asconfig"
)
