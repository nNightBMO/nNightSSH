VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS  = -s -w -X main.version=$(VERSION)

.PHONY: build install test vet fmt clean release

build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o bin/nssh ./cmd/nssh

install:
	go install -trimpath -ldflags "$(LDFLAGS)" ./cmd/nssh

test:
	go test ./...

vet:
	go vet ./...
	GOOS=windows go vet ./...
	GOOS=darwin go vet ./...

fmt:
	gofmt -l -w .

clean:
	rm -rf bin dist

# Cross-compile all six release targets. Never run in parallel with tests:
# clean would delete bin/ mid-flight.
release: clean
	GOOS=linux   GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/nssh-linux-amd64 ./cmd/nssh
	GOOS=linux   GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/nssh-linux-arm64 ./cmd/nssh
	GOOS=darwin  GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/nssh-darwin-amd64 ./cmd/nssh
	GOOS=darwin  GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/nssh-darwin-arm64 ./cmd/nssh
	GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/nssh-windows-amd64.exe ./cmd/nssh
	GOOS=windows GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/nssh-windows-arm64.exe ./cmd/nssh
