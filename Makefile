VERSION    ?= 1.0.0
BUILD_TIME ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS    := -X main.Version=$(VERSION) -X main.BuildTime=$(BUILD_TIME)
BIN        := bin/koto

.PHONY: koto koto-init koto-full test clean

# The host CLI. CGO is off so the binary is static.
koto:
	CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o $(BIN) .

# The guest init. Copied into every image as /koto-init.
koto-init:
	CGO_ENABLED=0 go build -o bin/koto-init ./guest

# Optional feature tags are not used in the split layout. All code is always built.
koto-full: koto koto-init

test:
	go test ./...

clean:
	rm -rf bin
