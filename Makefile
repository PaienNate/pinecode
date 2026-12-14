# Build the PineCode binary with the Web UI embedded in it.
#
# Node 24 lives in the login shell's PATH (see AGENTS.md), so every UI step runs
# through zsh -lic. Go lives outside the default PATH in this workspace.
#
# The steps are separate on purpose: `make backend` must work without a UI build
# (dist then holds only its placeholder), and `make embed` is the only step that
# writes the directory Go embeds.

GO ?= /usr/local/go/bin/go
ZSH ?= zsh
PNPM ?= pnpm

# The Vite build output, and the directory `//go:embed all:dist` reads. Point
# either somewhere else to stage a UI built elsewhere.
UI_DIST ?= ui/packages/app/dist
UI_EMBED_DIR ?= ui/dist

BINARY ?= bin/pinecode

# SemVer build metadata derived from Git tags (`v*`) and commit timestamp.
VERSION_DESC ?= $(shell git describe --tags --long --match "v*" --dirty 2>/dev/null || true)
BUILD_TIME ?= $(shell git show -s --format=%cI HEAD 2>/dev/null || date -u +%Y-%m-%dT%H:%M:%SZ)
VERSION_LDFLAGS := -X auth/internal/host/version.buildVersion=$(VERSION_DESC) -X auth/internal/host/version.buildTime=$(BUILD_TIME)

.DEFAULT_GOAL := build

.PHONY: all build ui embed backend clean help

all: build

help:
	@echo "make ui       build the Web UI into $(UI_DIST)"
	@echo "make embed    copy $(UI_DIST) into $(UI_EMBED_DIR) for go:embed"
	@echo "make backend  build the Go binary at $(BINARY)"
	@echo "make build    ui + embed + backend"
	@echo "make clean    remove build outputs, keeping the embed placeholder"

ui:
	$(ZSH) -lic 'cd $(CURDIR) && $(PNPM) -C ui build'

embed:
	@if [ ! -f "$(UI_DIST)/index.html" ]; then \
		echo "make embed: $(UI_DIST)/index.html is missing; run 'make ui' first" >&2; \
		exit 1; \
	fi
	@mkdir -p "$(UI_EMBED_DIR)"
	@find "$(UI_EMBED_DIR)" -mindepth 1 ! -name .gitkeep -exec rm -rf {} +
	@cp -R "$(UI_DIST)/." "$(UI_EMBED_DIR)/"
	@find "$(UI_EMBED_DIR)" -name '*.map' -delete
	@echo "embedded $(UI_DIST) -> $(UI_EMBED_DIR)"

backend:
	@mkdir -p "$(dir $(BINARY))"
	$(GO) build -trimpath -ldflags "$(VERSION_LDFLAGS)" -o "$(BINARY)" .

build: ui embed backend

clean:
	rm -rf "$(UI_DIST)" "$(BINARY)"
	@mkdir -p "$(UI_EMBED_DIR)"
	@find "$(UI_EMBED_DIR)" -mindepth 1 ! -name .gitkeep -exec rm -rf {} +
	@touch "$(UI_EMBED_DIR)/.gitkeep"
	@echo "cleaned $(UI_DIST), $(UI_EMBED_DIR) and $(BINARY)"
