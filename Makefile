.PHONY: build clean test run

BINARY_NAME=git-of-theseus-go

build:
	go build -o $(BINARY_NAME) main.go

clean:
	go clean
	rm -f $(BINARY_NAME)

test:
	go test ./...

run: build
	./$(BINARY_NAME)

install:
	go install .