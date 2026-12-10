SHELL := /usr/bin/env bash
.PHONY: ui build test test-race lint vet verify docker-build clean

DIST_DIR := dist
UNAME_S := $(shell uname -s)
ifeq ($(UNAME_S),Darwin)
LIB_EXT := dylib
else ifneq (,$(findstring MINGW,$(UNAME_S))$(findstring MSYS,$(UNAME_S))$(findstring CYGWIN,$(UNAME_S)))
LIB_EXT := dll
else
LIB_EXT := so
endif
LIB_OUT := $(DIST_DIR)/mistral.$(LIB_EXT)

ui:
	pnpm --dir web install --frozen-lockfile
	pnpm --dir web build
	pnpm --dir web verify:singlefile
	cp web/dist/index.html internal/webui/assets/index.html

build:
	mkdir -p $(DIST_DIR)
	CGO_ENABLED=1 go build -trimpath -buildvcs=false -buildmode=c-shared -ldflags='-s -w' -o $(LIB_OUT) ./cmd/mistral

test:
	go test -count=1 ./...

test-race:
	go test -race -count=1 ./...

vet:
	go vet ./...

lint:
	golangci-lint run ./...

verify: vet lint test-race build

docker-build:
	docker build --platform linux/amd64 -f Dockerfile.build --output type=local,dest=$(DIST_DIR) .

clean:
	rm -rf $(DIST_DIR) web/dist
