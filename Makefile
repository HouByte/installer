SHELL := /bin/sh

GO ?= go
MANIFEST ?= tests/fixtures/reusable-product/release/product.yaml

.PHONY: check fmt fmt-check vet test race schemas-check validate repo-check build clean

check: fmt-check vet schemas-check test race validate repo-check

fmt:
	gofmt -w $$(find cmd internal schemas -name '*.go')

fmt-check:
	@files="$$(gofmt -l $$(find cmd internal schemas -name '*.go'))"; \
	if [ -n "$$files" ]; then \
		echo "Go files need formatting:"; \
		echo "$$files"; \
		exit 1; \
	fi

vet:
	$(GO) vet ./...

schemas-check:
	$(GO) test ./schemas

test:
	$(GO) test ./...

race:
	$(GO) test -race -count=1 ./...

validate:
	$(GO) run ./cmd/installer validate --manifest $(MANIFEST)
	$(GO) run ./cmd/installer validate --manifest templates/product/release/product.yaml
	$(GO) run ./cmd/installer validate --manifest tests/fixtures/native-product/release/product.yaml
	$(GO) run ./cmd/installer release matrix --manifest $(MANIFEST) --version 0.0.0
	$(GO) run ./cmd/installer ci areas --config .github/ci-areas.yaml --base HEAD --root .

repo-check:
	./scripts/check-repo.sh

build:
	mkdir -p bin
	$(GO) build -trimpath -o bin/installer ./cmd/installer

clean:
	rm -rf bin release-dist
