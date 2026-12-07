.PHONY: verify build vet lint test arch-lint

verify: gofmt-check vet build lint test arch-lint
	@echo "All checks passed"

gofmt-check:
	@if [ -n "$$(gofmt -l .)" ]; then echo "gofmt check failed; run 'gofmt -w .'"; exit 1; fi

vet:
	go vet ./...

build:
	go build ./...

lint:
	go install github.com/golangci/golangci-lint/cmd/golangci-lint@v2.6.4
	golangci-lint run --config=.golangci.yml

test:
	go test -race -cover ./...

arch-lint:
	go-arch-lint check
