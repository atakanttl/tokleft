.PHONY: build install test vet clean

build:
	go build -o tokleft ./cmd/tokleft

install: build
	mkdir -p $(HOME)/.local/bin
	cp tokleft $(HOME)/.local/bin/tokleft.tmp && mv -f $(HOME)/.local/bin/tokleft.tmp $(HOME)/.local/bin/tokleft

test:
	go test ./...

vet:
	go vet ./...

clean:
	rm -f tokleft
