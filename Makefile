export GOMODCACHE := $(CURDIR)/.cache/go/mod
export GOCACHE := $(CURDIR)/.cache/go/build

.PHONY: test build e2e

test:
	go test ./...

e2e:
	go test ./internal/agent/ -run TestEffortE2E -v -timeout 120s

build:
	mkdir -p bin
	go build -o bin/ctrl84 ./cmd/ctrl84
