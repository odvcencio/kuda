.PHONY: all build install release vet test test-race doctor bootstrap fuzz-smoke cell-run clean

GOWORK := off
CGO_ENABLED ?= 0
KUDA_BIN := dist/kuda
PREFIX ?= $(HOME)/.local
INSTALL_BIN ?= $(PREFIX)/bin/kuda

all: build

build:
	@mkdir -p dist
	GOWORK=$(GOWORK) CGO_ENABLED=$(CGO_ENABLED) go build -o $(KUDA_BIN) ./cmd/kuda

install: build
	@mkdir -p $(dir $(INSTALL_BIN))
	install -m 0755 $(KUDA_BIN) $(INSTALL_BIN)

release:
	bash ./scripts/release_native.sh

vet:
	GOWORK=$(GOWORK) CGO_ENABLED=0 go vet ./...
	GOWORK=$(GOWORK) CGO_ENABLED=1 go vet ./...

test:
	GOWORK=$(GOWORK) CGO_ENABLED=$(CGO_ENABLED) go test -count=1 ./...

test-race:
	GOWORK=$(GOWORK) go test -race -count=1 ./...

doctor: build
	./$(KUDA_BIN) doctor

bootstrap:
	bash ./selfhost/run_bootstrap.sh

fuzz-smoke:
	GOWORK=$(GOWORK) go test ./frontend -run='^$$' -fuzz=FuzzParseCheckLowerFormat -fuzztime=3s
	GOWORK=$(GOWORK) go test ./pkg -run='^$$' -fuzz=FuzzParseManifest -fuzztime=3s
	GOWORK=$(GOWORK) go test ./dsl/arbiter -run='^$$' -fuzz=FuzzParseAndLowerArbiter -fuzztime=3s

cell-run: build
	./$(KUDA_BIN) cell-run examples/hello_cell.kd

clean:
	rm -rf dist
