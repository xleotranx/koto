.PHONY: check vet lint test test-nocgo build run package dev

check: vet lint test test-nocgo build

vet:
	GOWORK=off go tool mygo vet .

lint:
	GOTOOLCHAIN=$$(go env GOVERSION) GOWORK=off go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0 run

test:
	GOWORK=off go test -race ./...

test-nocgo:
	GOWORK=off CGO_ENABLED=0 go test ./...

build:
	GOWORK=off go build ./...

run:
	go run .

package:
	CGO_ENABLED=1 GOWORK=off go tool mygo build

# dev runs a development build and rebuilds it as you edit. A line
# OPENCODE_API_KEY=... in .env saves it from asking for the Keychain each time.
dev:
	set -a; if [ -f .env ]; then . ./.env; fi; set +a; CGO_ENABLED=1 GOWORK=off go tool mygo dev
