GO      ?= $(shell command -v /Users/leman/.g/go/bin/go 2>/dev/null || command -v go)
BINDIR  := bin
BINARY  := $(BINDIR)/voyager
HELPER  := $(BINDIR)/voyager-vz

VERSION    ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo "v0.1.0")
COMMIT     ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo "none")
BUILD_DATE ?= $(shell date -u +"%Y-%m-%dT%H:%M:%SZ")
LDFLAGS    := -s -w \
	-X 'voyager/pkg/cli.Version=$(VERSION)' \
	-X 'voyager/pkg/cli.Commit=$(COMMIT)' \
	-X 'voyager/pkg/cli.BuildDate=$(BUILD_DATE)'

.PHONY: all build sign test validate e2e clean

all: build

build:
	@mkdir -p $(BINDIR)
	$(GO) build -ldflags "$(LDFLAGS)" -o $(BINARY) ./cmd/voyager
	$(GO) build -ldflags "$(LDFLAGS)" -o $(HELPER) ./cmd/voyager-vz
	codesign --entitlements entitlements.plist --force -s - $(BINARY)
	codesign --entitlements entitlements.plist --force -s - $(HELPER)

test:
	$(GO) test -v ./pkg/...

validate: build
	./$(BINARY) validate -f examples/full.yaml
	./$(BINARY) images

e2e: build
	./$(BINARY) create -f examples/full.yaml
	./$(BINARY) list
	./$(BINARY) ssh full-debian "uname -a && ip -4 addr show && lsblk"

clean:
	rm -rf $(BINDIR)
