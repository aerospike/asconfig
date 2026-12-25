// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"crypto/fips140"
	"errors"
	"fmt"

	as "github.com/aerospike/aerospike-client-go/v8"
	"github.com/aerospike/tools-common-go/client"

	"github.com/aerospike/asconfig/fips"
)

var errFIPSInternalAuth = errors.New("internal users can't log in with a password in FIPS 140-3 mode: " +
	"use --auth PKI, or --auth EXTERNAL for LDAP, with --tls-enable")

// newClientPolicy returns the policy to connect to a server with.
func newClientPolicy(asConfig *client.AerospikeConfig) (*as.ClientPolicy, error) {
	policy, err := asConfig.NewClientPolicy()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUnableToCreateClientPolicy, err)
	}

	if fips140.Enabled() {
		logger.Info(fips.Status())
	}

	if err = checkFIPSAuth(policy, fips140.Enabled()); err != nil {
		return nil, err
	}

	return policy, nil
}

// checkFIPSAuth refuses a login that FIPS 140-3 mode doesn't allow. The server
// and the Go client refuse it too, but neither names the options to use.
func checkFIPSAuth(policy *as.ClientPolicy, fipsMode bool) error {
	if fipsMode && policy.AuthMode == as.AuthModeInternal && policy.RequiresAuthentication() {
		return errFIPSInternalAuth
	}

	return nil
}
