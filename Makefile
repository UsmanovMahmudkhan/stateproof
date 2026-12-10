DOCKER ?= docker
GO ?= go
GOFMT ?= gofmt
MAVEN ?= mvn
MAVEN_FLAGS ?=
BUILD_MODE ?= docker
POSTGRES_IMAGE := postgres:17.10-alpine@sha256:742f40ea20b9ff2ff31db5458d127452988a2164df9e17441e191f3b72252193

.PHONY: build fixtures postgres test demo acceptance failure-cases build-native fixtures-native fixtures-images test-native isolation

build:
	$(DOCKER) build --target cli-artifact --output type=local,dest=bin .
	$(DOCKER) build --target runner --tag stateproof-runner:local .

fixtures:
	$(DOCKER) build --target baseline --tag stateproof-commerce:baseline examples/commerce
	$(DOCKER) build --target candidate --tag stateproof-commerce:candidate examples/commerce

postgres:
	$(DOCKER) image inspect "$(POSTGRES_IMAGE)" >/dev/null 2>&1 || $(DOCKER) pull "$(POSTGRES_IMAGE)"

test:
	$(DOCKER) build --target checks .

ifeq ($(BUILD_MODE),native)
demo: build-native fixtures-native postgres
else
demo: build fixtures postgres
endif
	bash tests/demo.sh

acceptance:
	bash tests/demo.sh

failure-cases:
	bash tests/failures.sh

build-native:
	mkdir -p bin
	CGO_ENABLED=0 $(GO) build -trimpath -buildvcs=false -o bin/stateproof ./cmd/stateproof
	$(DOCKER) build --target runner-native --tag stateproof-runner:local .

fixtures-native:
	$(MAVEN) $(MAVEN_FLAGS) --batch-mode --no-transfer-progress -f examples/commerce/pom.xml package
	$(MAKE) fixtures-images

fixtures-images:
	$(DOCKER) build --target baseline-native --tag stateproof-commerce:baseline examples/commerce
	$(DOCKER) build --target candidate-native --tag stateproof-commerce:candidate examples/commerce

test-native:
	files="$$($(GOFMT) -l compose.go cmd internal)" && test -z "$$files"
	$(GO) vet ./...
	$(GO) test -race ./...
	$(GO) test ./internal/diff -run '^$$' -fuzz '^FuzzRowOrder$$' -fuzztime 5s -parallel 2

isolation: postgres
	STATEPROOF_DOCKER_TESTS=1 $(GO) test -count 1 -v ./internal/sandbox
