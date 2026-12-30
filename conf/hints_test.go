// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

//go:build unit

package conf_test

import (
	"os"
	"testing"

	"github.com/aerospike/aerospike-management-lib/asconfig"
	"github.com/go-logr/logr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/aerospike/asconfig/conf"
	"github.com/aerospike/asconfig/schema"
)

func TestMain(m *testing.M) {
	schemas, err := schema.NewSchemaMap()
	if err != nil {
		panic(err)
	}

	asconfig.InitFromMap(logr.Discard(), schemas)
	os.Exit(m.Run())
}

func TestValidationErrorsHaveHints(t *testing.T) {
	const src = `service {
	cluster-name c
	proto-fd-mx 15000
	nonsense 1
}
heartbeat {
	mode mesh
}
network {
	service {
		port 3000
	}
	heartbeat {
		mode mesh
		port 3002
	}
	fabric {
		port 3001
	}
}
namespace my.ns {
	replication-factor 2
	sindex-builder-threads 5
	storage-engine memory {
		data-size 1G
		write-block-size 1M
		devicee /dev/a
		read-page-cache true
	}
	set s1 {
		disable-eviciton true
	}
}
`

	const want = `context: (root)
	- description: Additional property heartbeat is not allowed, error-type: additional_property_not_allowed
	  hint: belongs in network
context: namespaces.my.ns
	- description: Additional property sindex-builder-threads is not allowed, error-type: additional_property_not_allowed
	  hint: belongs in service
context: namespaces.my.ns.sets.s1
	- description: Additional property disable-eviciton is not allowed, error-type: additional_property_not_allowed
	  hint: did you mean disable-eviction?
context: namespaces.my.ns.storage-engine
	- description: Additional property devicee is not allowed, error-type: additional_property_not_allowed
	  hint: did you mean device?
	- description: Additional property read-page-cache is not allowed, error-type: additional_property_not_allowed
	  hint: only for storage-engine device
	- description: Additional property write-block-size is not allowed, error-type: additional_property_not_allowed
	  hint: removed in 7.1.0
context: service
	- description: Additional property nonsense is not allowed, error-type: additional_property_not_allowed
	- description: Additional property proto-fd-mx is not allowed, error-type: additional_property_not_allowed
	  hint: did you mean proto-fd-max?
`

	cfg, err := asconfig.NewASConfigFromBytes(logr.Discard(), []byte(src), asconfig.AeroConfig)
	require.NoError(t, err)

	verrs, err := conf.NewConfigValidator(cfg, logr.Discard(), "8.2.1.3").WithFormat(asconfig.AeroConfig).Validate()
	require.ErrorIs(t, err, conf.ErrConfigValidation)
	assert.Equal(t, want, verrs.Error())
}
