// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

//go:build integration

package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	as "github.com/aerospike/aerospike-client-go/v8"
	mgmtLibInfo "github.com/aerospike/aerospike-management-lib/info"
	"github.com/docker/docker/client"
	"github.com/go-logr/logr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/aerospike/asconfig/testutils"
)

const diffServerImage = "aerospike/aerospike-server-enterprise:8.2.1.0"

// TestDiffServer compares a server with the file that it was started from, which
// has no differences, and then with changes on either side.
func TestDiffServer(t *testing.T) {
	dockerClient, err := client.NewClientWithOpts(client.FromEnv, client.WithAPIVersionNegotiation())
	require.NoError(t, err)

	confPath := filepath.Join("testdata", "diff-server", "aerospike.conf")
	id, ip := runServer("", diffServerImage, confPath, nil, testutils.DockerAuth{}, dockerClient, t)

	t.Cleanup(func() { assert.NoError(t, stopServer(id, dockerClient)) })

	server := mgmtLibInfo.NewAsInfo(logr.Discard(), as.NewHost(ip, 3000), as.NewClientPolicy())

	require.Eventually(t, func() bool {
		status, infoErr := server.RequestInfo("status")
		return infoErr == nil && status["status"] == "ok"
	}, 30*time.Second, 500*time.Millisecond, "the server did not start")

	source, err := os.ReadFile(confPath)
	require.NoError(t, err)

	// The file that the server runs, in both formats. The server drops itself
	// from its seeds shortly after it starts.
	require.Eventually(t, func() bool {
		out, _ := diffServer(t, ip, confPath)
		return out == ""
	}, 10*time.Second, time.Second, "the file that the server was started from differs")

	yamlPath := filepath.Join(t.TempDir(), "aerospike.yaml")
	convert := exec.Command(binPath+"/asconfig.test", "convert", "-a", "8.2.1", "-o", yamlPath, confPath)
	convert.Env = []string{"GOCOVERDIR=" + coveragePath}
	convertOut, err := convert.CombinedOutput()
	require.NoError(t, err, string(convertOut))

	out, stderr := diffServer(t, ip, yamlPath)
	assert.Empty(t, out)
	assert.Contains(t, stderr, "service.service-threads (")

	// A change to a setting that the server has at its default.
	changedPath := filepath.Join(t.TempDir(), "aerospike.conf")
	changed := strings.Replace(string(source), "replication-factor 2", "replication-factor 3", 1)
	require.NoError(t, os.WriteFile(changedPath, []byte(changed), tempFilePermissions))

	out, _ = diffServer(t, ip, changedPath)
	assert.Contains(t, out, "\nnamespaces.{test}.replication-factor:\n\t<: 3\n\t>: 2\n\n")

	// Changes to the server at runtime.
	for _, command := range []string{
		"set-config:context=service;proto-fd-max=9000",
		"set-config:context=namespace;id=test;nsup-period=300",
		"set-config:context=namespace;id=test;set=other;disable-eviction=true",
		"log-set:id=0;misc=debug",
	} {
		result, infoErr := server.RequestInfo(command)
		require.NoError(t, infoErr)
		require.Equal(t, "ok", result[command], command)
	}

	out, _ = diffServer(t, ip, confPath)
	_, diffs, _ := strings.Cut(out, "\n")
	assert.Equal(t, `logging.{console}.misc:
	<: info
	>: DEBUG
namespaces.{test}.nsup-period:
	<: 120
	>: 300
>: namespaces.{test}.sets.{other}.disable-eviction
service.proto-fd-max:
	<: 15000
	>: 9000

`, diffs)
}

// diffServer runs `asconfig diff server`, and returns what it writes to stdout
// and stderr. It exits with an error if, and only if, there are differences.
func diffServer(t *testing.T, ip, path string) (string, string) {
	t.Helper()

	var stdout, stderr bytes.Buffer

	diff := exec.Command(binPath+"/asconfig.test", "diff", "server", "--no-config-file", "-h", ip, path)
	diff.Env = []string{"GOCOVERDIR=" + coveragePath}
	diff.Stdout, diff.Stderr = &stdout, &stderr

	err := diff.Run()
	assert.Equal(t, stdout.Len() > 0, err != nil, stderr.String())

	return stdout.String(), stderr.String()
}
