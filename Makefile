# DSH Go Desktop Launcher -- Makefile
#
# Common usage:
#   make            # build for the current OS (Windows -> exe, Linux -> binary)
#   make windows    # cross-compile the Windows amd64 GUI exe (from WSL/Linux)
#   make tidy fmt vet test clean
#   make install-service   # install dsh-web.service (run inside WSL as root)

GO ?= go
GOOS_DETECTED := $(shell $(GO) env GOOS 2>/dev/null)
GOOS ?= $(GOOS_DETECTED)
GOARCH ?= amd64
CGO_ENABLED ?= 0

NAME := dsh-launcher
PKG := ./cmd/$(NAME)
DIST := dist
EXE := $(DIST)/$(NAME)$(if $(filter windows,$(GOOS)),.exe,)
ICON := cmd/$(NAME)/assets/dsh.ico
SYSO := cmd/$(NAME)/rsrc_windows_amd64.syso

ifeq ($(GOOS),windows)
LDFLAGS := -s -w -H windowsgui
else
LDFLAGS := -s -w
endif

.DEFAULT_GOAL := all

.PHONY: all check build windows cross tidy fmt vet test install-service icon clean help

all: check build

## Verify the Go toolchain is available.
check:
	@command -v $(GO) >/dev/null 2>&1 || { \
		echo "error: go toolchain not found (set GO=/path/to/go)"; exit 1; \
	}

## Build for the host OS (set GOOS=windows for an explicit Windows build).
build: check
	@mkdir -p $(DIST)
	CGO_ENABLED=$(CGO_ENABLED) GOOS=$(GOOS) GOARCH=$(GOARCH) \
		$(GO) build -trimpath -ldflags '$(LDFLAGS)' -o $(EXE) $(PKG)
	@echo "Built $(EXE)"

## Cross-compile the Windows amd64 GUI executable (typical WSL/Linux flow).
windows: check
	@mkdir -p $(DIST)
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 \
		$(GO) build -trimpath -ldflags '-s -w -H windowsgui' -o $(DIST)/$(NAME).exe $(PKG)
	@echo "Built $(DIST)/$(NAME).exe"

cross: windows

tidy:
	$(GO) mod tidy

fmt:
	$(GO) fmt ./...

vet:
	CGO_ENABLED=$(CGO_ENABLED) GOOS=$(GOOS) GOARCH=$(GOARCH) $(GO) vet ./...

test:
	$(GO) test ./...

## Install the systemd service that runs DSH inside WSL (run as root in WSL).
install-service:
	bash ./install-wsl-service.sh

## Regenerate the Windows icon resource object (EXE icon) from the ICO.
icon:
	$(GO) run github.com/akavel/rsrc@v0.10.2 -ico $(ICON) -o $(SYSO)
	@echo "Regenerated $(SYSO)"

clean:
	rm -rf $(DIST)

help:
	@echo "Targets:"
	@echo "  all (default)   check + build for current OS"
	@echo "  build           build for \$$(GOOS)/\$$(GOARCH) into $(DIST)/"
	@echo "  windows/cross   cross-compile Windows amd64 GUI exe"
	@echo "  tidy            go mod tidy"
	@echo "  fmt             go fmt ./..."
	@echo "  vet             go vet ./..."
	@echo "  test            go test ./..."
	@echo "  install-service install dsh-web.service (WSL, root)"
	@echo "  icon            regenerate Windows icon resource ($(SYSO))"
	@echo "  clean           remove $(DIST)/"
