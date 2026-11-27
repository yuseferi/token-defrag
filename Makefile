BINARY := tokendefrag
LIGHTFOOT ?= $(shell command -v lightfoot 2>/dev/null)

.PHONY: build test test-plugin lint check bench perf screenshots demo

build:
	mkdir -p bin
	go build -trimpath -o bin/$(BINARY) ./cmd/tokendefrag
	ln -sf $(BINARY) bin/tdf

test:
	go test -race ./...

# The OpenCode plugin's tests need bun and a built binary.
test-plugin: build
	TOKENDEFRAG_BIN=$(CURDIR)/bin/$(BINARY) bun test plugins/opencode

lint:
	go vet ./...
	test -z "$$(gofmt -l cmd internal bench plugins)"

check: lint test build

# Regenerate docs/benchmarks.md from the synthetic corpus. Set LIGHTFOOT to a
# lightfoot executable to include the head-to-head comparison.
bench: build
	go run ./bench -out docs/benchmarks.md -json docs/assets/benchmarks.json -bin bin/$(BINARY) $(if $(LIGHTFOOT),-lightfoot $(LIGHTFOOT))

perf:
	go test -run '^$$' -bench . -benchmem ./internal/estimate

# Capture real CLI output on the synthetic corpus, then render docs graphics.
# Needs `npm --prefix scripts ci --ignore-scripts` once.
screenshots: build
	tmp=$$(mktemp -d) && go run ./bench -keep "$$tmp" -out /dev/null && \
		bin/$(BINARY) estimate --root "$$tmp" --since 0d --top 3 > docs/assets/estimate.txt; \
		status=$$?; rm -rf "$$tmp"; exit $$status
	node scripts/render-assets.mjs

# Record docs/assets/demo.gif with vhs on the synthetic corpus.
demo: build
	rm -rf .demo && mkdir -p .demo/data && go run ./bench -keep .demo/claude/projects -out /dev/null -runs 1
	PATH="$(CURDIR)/bin:$$PATH" TOKENDEFRAG_DEMO="$(CURDIR)/.demo" vhs docs/demo.tape
	rm -rf .demo
