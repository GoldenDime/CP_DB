.PHONY: test generate lint
test:
	go test -race ./...
generate:
	sqlc generate
lint:
	golangci-lint run ./...
