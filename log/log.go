// Copyright 2023 Aerospike
// SPDX-License-Identifier: Apache-2.0

package log

import (
	"github.com/sirupsen/logrus"
)

// GetLogLevels - log levels are the same as logrus.
func GetLogLevels() []string {
	levels := make([]string, len(logrus.AllLevels))

	for i, lvl := range logrus.AllLevels {
		text, _ := lvl.MarshalText()
		levels[i] = string(text)
	}

	return levels
}
