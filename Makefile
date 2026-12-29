VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
export VERSION

.PHONY: build test fuzz bench lint web npm release docs clean

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X github.com/savagine/marklessx.Version=$(VERSION)" -o marklessx ./cmd/marklessx

test:
	go test ./...

fuzz:
	go test -run xxx -fuzz FuzzClean -fuzztime 1500000x -fuzzminimizetime 5x .

bench:
	go test -run xxx -bench . .

lint:
	test -z "$$(gofmt -l .)"
	go vet ./...
	GOOS=js GOARCH=wasm go vet ./cmd/wasm

web:
	./scripts/build-web.sh

npm:
	./scripts/build-npm.sh
	node npm/test.mjs

release:
	./scripts/build-release.sh

docs:
	go run ./scripts/gendocs

clean:
	rm -rf dist marklessx
