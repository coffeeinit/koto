VERSION    ?= 1.0.0-beta
BUILD_TIME ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS    := -s -w -X main.Version=$(VERSION) -X main.BuildTime=$(BUILD_TIME)
BIN        := bin/koto
INIT_BIN   := bin/koto-init
PREFIX     ?= /usr/local/bin

.PHONY: koto koto-init koto-full build-all fmt fmt-check vet test test-race commands-check install clean size

# Host CLI + single-binary fallback /koto-init (CGO_ENABLED=0 for fully static binary).
koto:
	@mkdir -p bin
	CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/koto

# Standalone minimal guest PID 1 init binary (kept slim for rootfs images).
koto-init:
	@mkdir -p bin
	CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags "-s -w" -o $(INIT_BIN) ./guest

# Build both host CLI and standalone slim /koto-init.
koto-full: koto koto-init

# Cross-compile static release binaries for linux/amd64 and linux/arm64.
build-all:
	@mkdir -p dist
	@for arch in amd64 arm64; do \
		echo "building linux/$$arch..."; \
		CGO_ENABLED=0 GOOS=linux GOARCH=$$arch go build -trimpath -buildvcs=false -ldflags "$(LDFLAGS)" -o dist/koto-linux-$$arch ./cmd/koto; \
		CGO_ENABLED=0 GOOS=linux GOARCH=$$arch go build -trimpath -buildvcs=false -ldflags "-s -w" -o dist/koto-init-linux-$$arch ./guest; \
	done
	cd dist && sha256sum koto-* > SHA256SUMS

fmt:
	gofmt -w .

fmt-check:
	@test -z "$$(gofmt -l .)" || { gofmt -l .; exit 1; }

vet:
	go vet ./...

test:
	go test ./...

# V1 command-loop drift guard: doc vs registry vs dispatch/help.
commands-check:
	go test -run TestV1CommandInventory -count=1 ./cmd/koto/

test-race:
	go test -race -v ./...

# Atomic replace (temp + rename): overwriting a running koto binary
# in place fails with "Text file busy" while supervisors execute it.
install: koto-full
	install -d $(PREFIX)
	install -m 0755 $(BIN) $(PREFIX)/.koto.tmp && mv -f $(PREFIX)/.koto.tmp $(PREFIX)/koto
	install -m 0755 $(INIT_BIN) $(PREFIX)/.koto-init.tmp && mv -f $(PREFIX)/.koto-init.tmp $(PREFIX)/koto-init

clean:
	rm -rf bin dist

# Slim binary report: static, CGO off, -trimpath -buildvcs=false
# -ldflags "-s -w", zero external Go dependencies (go.mod has none).
size: koto-full
	@ls -l $(BIN) $(INIT_BIN)
	@file $(BIN) $(INIT_BIN) || true
