.PHONY: verify build vet lint test arch-lint

verify: gofmt-check vet build lint test arch-lint
	@echo "All checks passed"

gofmt-check:
	go fmt ./...

vet:
	go vet ./...

build:
	go build ./...

lint:
	golangci-lint run --config=.golangci.yml

test:
	go test -race -cover ./...

arch-lint:
	go-arch-lint check
