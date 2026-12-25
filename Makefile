GO ?= go
NODE ?= node

.PHONY: build test test-web vet run clean

build:
	CGO_ENABLED=0 $(GO) build -trimpath -buildvcs=false -o motus .

test:
	$(GO) test -buildvcs=false ./...

test-web:
	$(NODE) --test tests/*.test.js

vet:
	$(GO) vet -buildvcs=false ./...

run:
	$(GO) run -buildvcs=false . $(ARGS)

clean:
	rm -f motus
