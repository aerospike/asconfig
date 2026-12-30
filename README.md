# Asconfig

A CLI tool for managing Aerospike configuration files.

## Overview

Asconfig allows you to validate and compare Aerospike configuration using a versioned YAML schema directory.
For more information and usage examples see the [Aerospike Configuration Tool docs](https://docs.aerospike.com/tools/asconfig).

## Build

Build asconfig using the included makefile and display usage information.

```shell
git clone https://github.com/aerospike/asconfig.git
cd asconfig
git submodule update --init
make
./bin/asconfig --help
```

The built binary is available at bin/asconfig.

Install or uninstall asconfig.

```shell
make install
```

```shell
make uninstall
```

Cleanup build and test files.

```shell
make clean
```

Building rpm, deb, and tar packages is also done using the makefile.
You will have to install fpm and rpmbuild to build all of these.

```shell
make rpm deb tar
```

The packages will be available in the pkg/ directory.

## Find and set parameters

`list parameters` shows where a parameter belongs. `--verbose` adds what it accepts, what it is for, and a link to the
[configuration reference](https://aerospike.com/docs/database/reference/config/).

```shell
asconfig list parameters sindex-builder-threads --aerospike-version 8.2.1 --verbose
```

`validate` and `convert` say what may be wrong with a parameter that isn't allowed: it belongs in another section, was
removed, or is misspelled.

`update` sets parameters in a conf or yaml file, and keeps its comments and order. A path has the names of sections in
braces, as `diff files` prints it. Without a section, the name has to have only one possible place.

```shell
asconfig update --aerospike-version 8.2.1 \
  --set sindex-builder-threads=5 \
  --set 'namespaces.{test}.storage-engine.flush-size=1M' \
  aerospike.conf --output aerospike.conf
```

It doesn't add a namespace or another section with a name or a type, or change a parameter that can have more than one
value, such as `address`.

The summaries and links are in `param/docs.json`. To update them from the documentation's repository:

```shell
make param-docs DOCS_REPO=/path/to/aerospike-websites
```

## Prepare a file for a newer server

`upgrade` reports what a file needs for a newer server version, and changes nothing: the parameters that aren't valid
any more and what to use instead, what works in another way without an error, what is deprecated, and what to do before
the upgrade. The exit code is 1 if the file has to change.

```shell
asconfig upgrade --from 6.4.0 --to 8.1.2 aerospike.conf
asconfig generate -h 10.0.0.1 | asconfig upgrade --to 8.1.2
```

What it knows about each version is in `upgrade/rules.yaml`. When a new schema doesn't have a parameter any more, a test
fails until that file says what to do about it.

## FIPS mode

On a Linux host in FIPS mode, where `/proc/sys/crypto/fips_enabled` is `1`, asconfig runs in FIPS 140-3 mode.
No option turns it on or off. asconfig uses the [Go Cryptographic Module](https://go.dev/doc/security/fips140) v1.0.0,
CMVP certificate #5247, which is built into the binary. It doesn't use the host's OpenSSL.

`asconfig --version` shows the mode and the module:

```text
FIPS 140-3 mode on (Go Cryptographic Module v1.0.0)
```

`generate` and `diff server`, which connect to a server, also log it. In FIPS mode, they:

- use TLS 1.2 and TLS 1.3 with FIPS-approved cipher suites only.
- log in with `--auth PKI`, or with `--auth EXTERNAL` for LDAP. Internal users can't log in with a password.
  A server in FIPS mode refuses that too.
- read an encrypted `--tls-keyfile` only if it is PKCS#8, encrypted with AES. To convert another key:
  `openssl pkcs8 -topk8 -v2 aes-256-cbc -in <key file> -out <new key file>`
- refuse `--auth EXTERNAL_INSECURE`, and `--tls-protocols` below TLS 1.2.

Build with `make`. A binary built with `go build` or `go install` doesn't have the validated module, and warns about
that on a host in FIPS mode.

On Linux, `.github/bin/test/fips_test.sh` tests a build against a server in FIPS mode. It needs docker, but not a host in
FIPS mode:

```shell
make
.github/bin/test/fips_test.sh ubuntu:24.04 "$PWD/bin/asconfig"
```

## Testing

Asconfig has unit and integration tests.

You can run the tests using the make file.

### Unit Tests

```shell
make unit
```

### Integration Tests

Integration tests require that docker is installed and running.
A path to an Aerospike feature key file should be defined at the `FEATKEY_DIR` environment variable.
For more information about the feature key file see the [feature-key docs](https://docs.aerospike.com/server/operations/configure/feature-key).

```shell
FEATKEY_DIR=/path/to/aerospike/features/dir make integration
```

### All Tests

```shell
FEATKEY_DIR=/path/to/aerospike/features/dir make test
```

### Test Coverage

```shell
FEATKEY_DIR=/path/to/aerospike/features/dir make view-coverage
```
