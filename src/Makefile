GO ?= go
NV_DIR ?= ../../nativeView
NV_BUILD ?= $(CURDIR)/build/nativeview
NV_ABS := $(abspath $(NV_BUILD))
CGO_LDFLAGS ?= -L$(NV_ABS) -Wl,-rpath,$(NV_ABS)
export CGO_LDFLAGS

.PHONY: all native cli gui auth fmt fmt-check vet test line-cap check run-gui run-cli

all: cli gui

native:
	cmake -S $(NV_DIR) -B $(NV_BUILD) -DNV_BUILD_SHARED=ON
	cmake --build $(NV_BUILD) --target nativeview_shared

cli:
	$(GO) build -o bin/mailcli ./cmd/mailcli
	$(GO) build -o bin/mailauth ./cmd/mailauth

gui: native
	$(GO) build -o bin/mailgui ./cmd/mailgui

auth: cli
	./bin/mailauth --set

fmt:
	gofmt -w .

fmt-check:
	@test -z "$$(gofmt -l .)" || (gofmt -l .; exit 1)

vet:
	$(GO) vet ./...

test:
	$(GO) test ./...

line-cap:
	@bad=0; for f in $$(find . -type f \( -name '*.go' -o -name '*.js' -o -name '*.css' -o -name '*.html' \) -not -path './bin/*'); do n=$$(wc -l < "$$f"); if [ "$$n" -gt 1000 ]; then echo "$$f: $$n lines"; bad=1; fi; done; exit $$bad

check: native fmt-check vet test line-cap

run-gui: gui
	./bin/mailgui

run-cli: cli
	./bin/mailcli status
