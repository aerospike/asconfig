# Copyright 2023 Aerospike
# SPDX-License-Identifier: Apache-2.0
#
# Variables required for this Makefile
ROOT_DIR = $(shell dirname $(realpath $(firstword $(MAKEFILE_LIST))))
# The one string the binary is stamped from and the packages are named from, so
# the two can never disagree: CI passes it on both legs (linux via
# build_package.sh, which exports the workflow's BUILD_VERSION as VERSION; macOS
# via `make VERSION=` on the command line), and pkg/Makefile folds any rcN out of
# the package names. Embedded whole, because SetupRoot splits it: 0.21.4-rc1
# reports "Version 0.21.4 / Build rc1". Unset (local build): git describe.
VERSION ?= $(shell git describe --tags --always --abbrev=9)
# The Go Cryptographic Module every build links: v1.0.0, CMVP certificate #5247.
# It has to be a version with a certificate, not one still in validation. FIPS
# 140-3 mode stays off by default (see the go:debug line in main.go), and turns on
# only on a Linux host in FIPS mode. `:=`, so that a GOFIPS140 in the environment
# doesn't change it. build_package.sh and test_execute.bats read it from here.
GOFIPS140 := v1.0.0
GO_ENV_VARS = GOFIPS140=$(GOFIPS140)
INSTALL_DIR = /usr/local/bin
TESTDATA_DIR = $(ROOT_DIR)/testdata
COVERAGE_DIR = $(TESTDATA_DIR)/coverage
COV_UNIT_DIR = $(COVERAGE_DIR)/unit
COV_INTEGRATION_DIR = $(COVERAGE_DIR)/integration
ASCONFIG = asconfig
BUILD_DIR = $(ROOT_DIR)/bin
ACONFIG_BIN = $(BUILD_DIR)/$(ASCONFIG)

ifdef GOOS
GO_ENV_VARS += GOOS=$(GOOS)
endif

ifdef GOARCH
GO_ENV_VARS += GOARCH=$(GOARCH)
endif

SOURCES := $(shell find . -name "*.go")

# Builds asconfig binary. `$(shell)` swallows a failed git describe (no .git in a
# source tarball, or a container checkout without safe.directory) and leaves
# VERSION empty, which would link -X 'cmd.VERSION=' and produce a binary
# reporting a bare "Version" line. Checked here rather than at parse time, so a
# gitless tarball can still run clean/help/lint.
$(ACONFIG_BIN): $(SOURCES)
	@test -n '$(VERSION)' \
		|| { echo "ERROR: VERSION is empty -- \`git describe\` failed. Pass VERSION=<version> explicitly, or set \`git config --global --add safe.directory $(ROOT_DIR)\`" >&2; exit 1; }
	$(GO_ENV_VARS) go build -ldflags="-X 'github.com/aerospike/asconfig/cmd.VERSION=$(VERSION)'" -o $(ACONFIG_BIN) .

.PHONY: print-gofips140
print-gofips140:
	@echo $(GOFIPS140)

# Clean up
.PHONY: clean
clean:
	$(RM) bin/*
	$(RM) -r $(COVERAGE_DIR)/*
	$(RM) -r $(TESTDATA_DIR)/bin/*
	$(MAKE) -C $(ROOT_DIR)/pkg/ $@

PHONY: install
install: $(ACONFIG_BIN)
	install -m 755 $(ACONFIG_BIN) $(INSTALL_DIR)

PHONY: uninstall
uninstall:
	rm $(INSTALL_DIR)/$(ASCONFIG)

# fpm is needed to build these artifacts
.PHONY: all
all: $(ACONFIG_BIN) deb rpm tar

.PHONY: deb
deb: $(ACONFIG_BIN)
	$(MAKE) -C $(ROOT_DIR)/pkg/ $@

.PHONY: rpm
rpm: $(ACONFIG_BIN)
	$(MAKE) -C $(ROOT_DIR)/pkg/ $@

.PHONY: tar
tar: $(ACONFIG_BIN)
	$(MAKE) -C $(ROOT_DIR)/pkg/ $@

OS = $(shell uname)

.PHONY: osx-pkg
osx-pkg:
	@test '$(OS)' = 'Darwin' || { echo "ERROR: osx-pkg is only supported on macOS (Darwin), not $(OS)" >&2; exit 1; }
	$(MAKE) $(ACONFIG_BIN)
	$(MAKE) -C $(ROOT_DIR)/pkg/ $@

# Where the configuration reference of the documentation is in its repository.
DOCS_REPO ?= ../aerospike-websites
PARAM_DOCS_DIR = $(DOCS_REPO)/apps/doc/reference/database/reference/config/contexts

# Updates the parameters' summaries and links, for 'asconfig list parameters'. Run
# it for each release, with the documentation's main branch checked out.
.PHONY: param-docs
param-docs:
	@test -d '$(PARAM_DOCS_DIR)' || { echo "ERROR: $(PARAM_DOCS_DIR) not found. Pass DOCS_REPO=<path to aerospike-websites>" >&2; exit 1; }
	go run ./param/gendocs -source '$(PARAM_DOCS_DIR)' -output param/docs.json

.PHONY: help
help:
	@echo "Available targets:"
	@echo "  install-golangci-lint  Install golangci-lint v2.13.2"
	@echo "  check-golangci-lint    Check if golangci-lint is installed"
	@echo "  go-lint                Run golangci-lint (auto-installs if needed)"
	@echo "  go-lint-fix            Run golangci-lint with --fix (auto-installs if needed)"
	@echo "  test                   Run unit and integration tests"
	@echo "  unit                   Run unit tests"
	@echo "  integration            Run integration tests"
	@echo "  coverage               Generate coverage report"
	@echo "  view-coverage          View coverage report in browser"
	@echo "  param-docs             Update the parameters' documentation (DOCS_REPO=<path to aerospike-websites>)"
	@echo "  clean                  Clean build artifacts"
	@echo "  install                Install asconfig to $(INSTALL_DIR)"
	@echo "  uninstall              Remove asconfig from $(INSTALL_DIR)"

.PHONY: test
test: integration unit

.PHONY: install-golangci-lint
install-golangci-lint:
	@echo "Installing golangci-lint..."
	@curl -sSfL https://raw.githubusercontent.com/golangci/golangci-lint/HEAD/install.sh | sh -s -- -b $$(go env GOPATH)/bin v2.13.2
	@echo "golangci-lint installed successfully!"
	@golangci-lint --version

.PHONY: check-golangci-lint
check-golangci-lint:
	@which golangci-lint > /dev/null || (echo "golangci-lint not found. Run 'make install-golangci-lint' to install it." && exit 1)

.PHONY: go-lint
go-lint:
	@which golangci-lint > /dev/null || (echo "golangci-lint not found. Installing..." && $(MAKE) install-golangci-lint)
	golangci-lint run --config .golangci.yml

.PHONY: go-lint-fix
go-lint-fix:
	@which golangci-lint > /dev/null || (echo "golangci-lint not found. Installing..." && $(MAKE) install-golangci-lint)
	golangci-lint run --config .golangci.yml --fix

# Keep old format targets for backward compatibility
.PHONY: format
format: go-lint

.PHONY: format-fix
format-fix: go-lint-fix

.PHONY: integration
integration:
	mkdir -p $(COV_INTEGRATION_DIR) || true
	go test -tags=integration -timeout 30m

.PHONY: unit
unit:
	mkdir -p $(COV_UNIT_DIR) || true
	go test -tags=unit -cover ./... -args -test.gocoverdir=$(COV_UNIT_DIR)

.PHONY: coverage
coverage: test
	go tool covdata textfmt -i="$(COV_INTEGRATION_DIR),$(COV_UNIT_DIR)" -o=$(COVERAGE_DIR)/total.cov

PHONY: view-coverage
view-coverage: coverage
	go tool cover -html=$(COVERAGE_DIR)/total.cov
