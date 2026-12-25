// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

//go:build unit

package cmd

import (
	"strings"
	"testing"

	as "github.com/aerospike/aerospike-client-go/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckFIPSAuth(t *testing.T) {
	policy := func(mode as.AuthMode, user, password string) *as.ClientPolicy {
		p := as.NewClientPolicy()
		p.AuthMode, p.User, p.Password = mode, user, password

		return p
	}

	tests := map[string]struct {
		policy  *as.ClientPolicy
		fips    bool
		refused bool
	}{
		"internal login":                    {policy(as.AuthModeInternal, "admin", "admin"), true, true},
		"internal login without a password": {policy(as.AuthModeInternal, "admin", ""), true, true},
		"no login":                          {policy(as.AuthModeInternal, "", ""), true, false},
		"external login":                    {policy(as.AuthModeExternal, "alice", "pw"), true, false},
		"PKI login":                         {policy(as.AuthModePKI, "", ""), true, false},
		"internal login outside FIPS mode":  {policy(as.AuthModeInternal, "admin", "admin"), false, false},
		"external login outside FIPS mode":  {policy(as.AuthModeExternal, "alice", "pw"), false, false},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			err := checkFIPSAuth(tc.policy, tc.fips)
			if !tc.refused {
				require.NoError(t, err)
				return
			}

			require.ErrorIs(t, err, errFIPSInternalAuth)
			assert.Contains(t, err.Error(), "--auth PKI")
			assert.Contains(t, err.Error(), "--auth EXTERNAL")
		})
	}
}

func TestVersionReportsFIPSMode(t *testing.T) {
	out := runVersion(t)
	assert.Regexp(t, `(?m)^Version `, out)
	assert.Regexp(t, `(?m)^FIPS 140-3 mode (on|off) \(.*Go Cryptographic Module.*\)$`, out)
}

func runVersion(t *testing.T) string {
	t.Helper()

	cmd := NewRootCmd()
	out := &strings.Builder{}
	cmd.SetOut(out)
	cmd.SetArgs([]string{"--version"})
	require.NoError(t, cmd.Execute())

	return out.String()
}
