.PHONY: run run-minimal test vet fmt check build build-all build-server clean

GO ?= go

## Run the demo starter app
run:
	$(GO) run ./examples/demo

## Run the minimal example
run-minimal:
	$(GO) run ./examples/minimal

## Run all tests
test:
	$(GO) test ./...

## Run go vet
vet:
	$(GO) vet ./...

## Format check (fails if any file is unformatted)
fmt:
	@test -z "$$(gofmt -l .)" || (echo "unformatted files above — run: gofmt -w ." && exit 1)

## Test + vet + format check
check: fmt vet test

## Build the demo for this platform into bin/
build:
	mkdir -p bin
	CGO_ENABLED=0 $(GO) build -trimpath -o bin/snappy-demo ./examples/demo

## Cross-compile the demo for every desktop platform into dist/
## (pure Go + stdlib: no CGO, so this just works)
build-all:
	mkdir -p dist
	@for target in "linux amd64" "linux arm64" "darwin amd64" "darwin arm64" "windows amd64" "windows arm64"; do \
		set -- $$target; \
		ext=""; [ "$$1" = windows ] && ext=".exe"; \
		echo "building $$1/$$2"; \
		CGO_ENABLED=0 GOOS=$$1 GOARCH=$$2 $(GO) build -trimpath \
			-o dist/snappy-demo-$$1-$$2$$ext ./examples/demo || exit 1; \
	done

## Build the hosted server binary (Vercel entrypoint cmd/server) into ./server
build-server:
	CGO_ENABLED=0 $(GO) build -trimpath -o server ./cmd/server

clean:
	rm -rf bin dist server
