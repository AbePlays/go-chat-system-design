.PHONY: build compose-up compose-down fmt vet

build:
	go build ./...

compose-up:
	docker compose up --build

compose-down:
	docker compose down

fmt:
	test -z "$$(gofmt -l .)"

vet:
	go vet ./...
