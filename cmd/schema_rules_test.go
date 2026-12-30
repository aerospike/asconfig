// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

//go:build unit

package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const schemaRulesConf = `service {
    cluster-name test
}

logging {
    console {
        context any info
    }
}

network {
    service {
        address any
        port 3000
    }

    heartbeat {
        mode mesh
        port 3002
        interval 150
        timeout 10
    }

    fabric {
        port 3001
    }
}

security {
    ldap {
        query-base-dn dc=example,dc=org
        server ldap://localhost:389
        token-hash-method sha-512
    }
}

namespace test {
    replication-factor 2

    storage-engine memory {
        data-size 1G
    }

    set s1 {
        default-ttl 100
    }
}
`

const schemaRulesStorage = `    storage-engine memory {
        data-size 1G
    }

`

// TestSchemaRules checks rules that a schema update brought in. Each config
// differs from schemaRulesConf only in the setting under test.
func TestSchemaRules(t *testing.T) {
	if err := InitializeGlobals(); err != nil {
		t.Fatalf("Failed to initialize globals for testing: %v", err)
	}

	versions := []string{
		"7.0.0", "7.1.0", "7.2.0", "8.0.0", "8.1.0", "8.1.1", "8.1.2", "8.2.0", "8.2.1",
	}

	tests := []struct {
		name        string
		old, new    string
		expectError bool
	}{
		{name: "unchanged"},
		{name: "set default-ttl -1", old: "default-ttl 100", new: "default-ttl -1"},
		{name: "set default-ttl -2", old: "default-ttl 100", new: "default-ttl -2", expectError: true},
		{name: "no storage-engine", old: schemaRulesStorage, expectError: true},
		{name: "token-hash-method sha-256", old: "sha-512", new: "sha-256"},
		{name: "token-hash-method md5", old: "sha-512", new: "md5", expectError: true},
	}

	for _, test := range tests {
		conf := schemaRulesConf
		if test.old != "" {
			conf = strings.Replace(conf, test.old, test.new, 1)
			if conf == schemaRulesConf {
				t.Fatalf("%s: the test config has no %q", test.name, test.old)
			}
		}

		path := filepath.Join(t.TempDir(), "aerospike.conf")
		if err := os.WriteFile(path, []byte(conf), 0o600); err != nil {
			t.Fatal(err)
		}

		for _, version := range versions {
			t.Run(test.name+"/"+version, func(t *testing.T) {
				cmd := newValidateCmd()
				if err := cmd.ParseFlags([]string{"--aerospike-version", version}); err != nil {
					t.Fatal(err)
				}

				err := cmd.RunE(cmd, []string{path})
				if test.expectError != (err != nil) {
					t.Errorf("expectError: %v does not match err: %v", test.expectError, err)
				}
			})
		}
	}
}
