.PHONY: all web build test test-race fmt fmt-check vet lint-sh lint-text check e2e-netns soak clean package package-all help

BINARY_NAME=raah-daro
CMD_DIR=./cmd/raah-daro
BUILD_DIR=./bin
DIST_DIR=./dist
VERSION?=$(shell tr -d '\r\n' < VERSION 2>/dev/null || git describe --tags --exact-match 2>/dev/null || echo "dev")
COMMIT?=$(shell git rev-parse --short HEAD 2>/dev/null || echo "none")
BUILD_DATE?=$(shell date -u +'%Y-%m-%dT%H:%M:%SZ' 2>/dev/null || echo "unknown")
GOTOOLCHAIN?=local
GOPROXY?=https://proxy.golang.org,direct
GOFLAGS?=-mod=vendor

LDFLAGS=-ldflags "-s -w -X main.Version=$(VERSION) -X main.Commit=$(COMMIT) -X main.BuildDate=$(BUILD_DATE)"

all: check build

web:
	GOTOOLCHAIN=$(GOTOOLCHAIN) go run ./scripts/build-web.go

build:
	@mkdir -p $(BUILD_DIR)
	GOTOOLCHAIN=$(GOTOOLCHAIN) GOPROXY=$(GOPROXY) go build $(GOFLAGS) $(LDFLAGS) -o $(BUILD_DIR)/$(BINARY_NAME) $(CMD_DIR)

package:
	@mkdir -p $(DIST_DIR)
	@echo "Building standalone release package for linux/amd64 ($(VERSION))..."
	@rm -rf /tmp/raah-daro-pkg-amd64 && mkdir -p /tmp/raah-daro-pkg-amd64
	GOTOOLCHAIN=$(GOTOOLCHAIN) GOPROXY=$(GOPROXY) CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build $(GOFLAGS) $(LDFLAGS) -o /tmp/raah-daro-pkg-amd64/$(BINARY_NAME) $(CMD_DIR)
	@cp install.sh /tmp/raah-daro-pkg-amd64/
	@chmod +x /tmp/raah-daro-pkg-amd64/$(BINARY_NAME) /tmp/raah-daro-pkg-amd64/install.sh
	@tar -czf $(DIST_DIR)/raah-daro-$(VERSION)-linux-amd64.tar.gz -C /tmp/raah-daro-pkg-amd64 .
	@rm -rf /tmp/raah-daro-pkg-amd64
	@cd $(DIST_DIR) && sha256sum raah-daro-$(VERSION)-linux-amd64.tar.gz > raah-daro-$(VERSION)-linux-amd64.tar.gz.sha256
	@echo "Package created: $(DIST_DIR)/raah-daro-$(VERSION)-linux-amd64.tar.gz"

package-all: package
	@mkdir -p $(DIST_DIR)
	@echo "Building standalone release package for linux/arm64 ($(VERSION))..."
	@rm -rf /tmp/raah-daro-pkg-arm64 && mkdir -p /tmp/raah-daro-pkg-arm64
	GOTOOLCHAIN=$(GOTOOLCHAIN) GOPROXY=$(GOPROXY) CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build $(GOFLAGS) $(LDFLAGS) -o /tmp/raah-daro-pkg-arm64/$(BINARY_NAME) $(CMD_DIR)
	@cp install.sh /tmp/raah-daro-pkg-arm64/
	@chmod +x /tmp/raah-daro-pkg-arm64/$(BINARY_NAME) /tmp/raah-daro-pkg-arm64/install.sh
	@tar -czf $(DIST_DIR)/raah-daro-$(VERSION)-linux-arm64.tar.gz -C /tmp/raah-daro-pkg-arm64 .
	@rm -rf /tmp/raah-daro-pkg-arm64
	@cd $(DIST_DIR) && sha256sum raah-daro-$(VERSION)-linux-arm64.tar.gz > raah-daro-$(VERSION)-linux-arm64.tar.gz.sha256
	@echo "Packages created in $(DIST_DIR)/"

test:
	GOTOOLCHAIN=$(GOTOOLCHAIN) go test $(GOFLAGS) -v ./...

test-race:
	GOTOOLCHAIN=$(GOTOOLCHAIN) go test $(GOFLAGS) -v -race ./...

fmt:
	go fmt ./...

fmt-check:
	@unfmt=$$(gofmt -l cmd internal tests scripts web); if [ -n "$$unfmt" ]; then echo "Unformatted Go files:"; echo "$$unfmt"; exit 1; fi; echo "fmt-check: 0 unformatted files"

vet:
	GOTOOLCHAIN=$(GOTOOLCHAIN) go vet $(GOFLAGS) ./...

lint-text:
	@set -e; for f in $$(git ls-files '*.sh' '*.go' '*.md' '*.js' '*.css' '*.html' 'Makefile' 'VERSION' 'go.mod' '.gitattributes' 2>/dev/null | grep -v '^vendor/'); do \
		[ -f "$$f" ] || continue; \
		cr=$$(tr -cd '\r' < "$$f" | wc -c); \
		if [ "$$cr" -gt 0 ]; then echo "CR character found in $$f ($$cr bytes)"; exit 1; fi; \
	done; echo "lint-text: all tracked text files are LF-only"

lint-sh: lint-text
	@set -e; for f in $$(find . -path ./vendor -prune -o -name '*.sh' -print); do \
		cr=$$(tr -cd '\r' < "$$f" | wc -c); \
		if [ "$$cr" -gt 0 ]; then echo "CR character found in $$f ($$cr bytes)"; exit 1; fi; \
		bash -n "$$f"; \
	done; echo "lint-sh: all shell scripts LF-only and bash -n clean"

check: check-quic-patch fmt-check vet lint-sh test test-race

e2e-netns: build
	bash ./tests/e2e/netns_e2e.sh

soak: build
	bash ./tests/soak/run_soak.sh

clean:
	rm -rf $(BUILD_DIR)

help:
	@echo "Available targets:"
	@echo "  release    - Static Linux binaries, checksums and standalone installer"
	@echo "  build      - Compile binary into bin/raah-daro"
	@echo "  test       - Run all unit tests"
	@echo "  test-race  - Run unit tests with data race detector"
	@echo "  fmt        - Format all Go source files"
	@echo "  vet        - Run go vet static analysis"
	@echo "  check      - Run fmt, vet, and tests"
	@echo "  e2e-netns  - Run isolated Linux network namespace E2E suite (requires root)"
	@echo "  soak       - Run isolated long-running soak test (default DURATION=24h, requires root)"
	@echo "  clean      - Remove compiled binaries"

# go mod vendor discards local quic-go changes. See docs/CHANGELOG_V7_PLATFORM.md.
.PHONY: check-quic-patch test-quic-patch
build package: check-quic-patch
check-quic-patch:
	@sha256sum -c patches/quic-go-brutal.sha256 || { echo 'quic-go drift: inspect patches/quic-go-brutal.patch before building'; exit 1; }

check: test-quic-patch
test-quic-patch: check-quic-patch
	GOTOOLCHAIN=$(GOTOOLCHAIN) go test $(GOFLAGS) github.com/quic-go/quic-go/internal/congestion github.com/quic-go/quic-go

.PHONY: release test-installer
# Match the build exercised by the isolated systemd rehearsal.
release: BUILD_DATE = $(shell git show -s --format=%ct HEAD 2>/dev/null || echo unknown)
release: check-quic-patch
	@mkdir -p "$(DIST_DIR)"
	@set -eu; for arch in amd64 arm64; do \
		echo "Building static linux/$$arch $(VERSION)"; \
		GOTOOLCHAIN=$(GOTOOLCHAIN) GOPROXY=off CGO_ENABLED=0 GOOS=linux GOARCH=$$arch \
		go build $(GOFLAGS) -trimpath -buildvcs=false $(LDFLAGS) -o "$(DIST_DIR)/raah-daro-linux-$$arch" $(CMD_DIR); \
	done
	install -m 0755 scripts/quick-install.sh "$(DIST_DIR)/quick-install.sh"
	install -m 0755 install.sh "$(DIST_DIR)/install.sh"
	cd "$(DIST_DIR)" && sha256sum raah-daro-linux-amd64 raah-daro-linux-arm64 quick-install.sh install.sh > SHA256SUMS && sha256sum -c SHA256SUMS

test-installer: release
	bash tests/installer/bash_install.sh
	python3 tests/installer/quick_install.py "$(DIST_DIR)"
