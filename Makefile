export GOMODCACHE := $(CURDIR)/.cache/go/mod
export GOCACHE := $(CURDIR)/.cache/go/build

.PHONY: test e2e build fmt fmt-check vet verify tidy-check setup-hooks

test:
	go test ./...

e2e:
	go test ./internal/agent/ -run TestEffortE2E -v -timeout 120s

build:
	mkdir -p bin
	go build -o bin/ctrl84 ./cmd/ctrl84

fmt:
	go fmt ./...

fmt-check:
	@output=$$(git ls-files -z '*.go' | xargs -0 gofmt -l); \
	if [ -n "$$output" ]; then \
		echo "ERROR: Go files need formatting:"; \
		echo "$$output"; \
		echo "Run 'make fmt' to fix."; \
		exit 1; \
	fi

vet:
	go vet ./...

verify:
	$(MAKE) fmt-check
	$(MAKE) vet
	$(MAKE) test
	$(MAKE) build

setup-hooks:
	git config core.hooksPath .githooks
	@echo "Git hooks configured (core.hooksPath = .githooks)."

tidy-check:
	go mod tidy
	git diff --exit-code -- go.mod go.sum || { echo "go.mod or go.sum needs tidying"; exit 1; }
