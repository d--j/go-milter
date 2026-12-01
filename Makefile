GO_MILTER_INTEGRATION_DIR := $(shell cd integration && go list -f '{{.Dir}}' github.com/d--j/go-milter/integration)

integration:
	docker build -q -t go-milter-integration "$(GO_MILTER_INTEGRATION_DIR)/docker" && \
	docker run --rm --hostname=mx.example.com -w /usr/src/root/integration -v $(PWD):/usr/src/root go-milter-integration \
	go run github.com/d--j/go-milter/integration/runner -filter '.*' -mtaFilter 'mock|postfix|sendmail' ./tests

.PHONY: integration

# Stalwart is experimental, so it is not part of the integration target (see integration/README.md)
integration-stalwart:
	docker build -q -t go-milter-integration "$(GO_MILTER_INTEGRATION_DIR)/docker" && \
	docker run --rm --hostname=mx.example.com -w /usr/src/root/integration -v $(PWD):/usr/src/root go-milter-integration \
	go run github.com/d--j/go-milter/integration/runner -filter '.*' -mtaFilter 'stalwart' ./tests

.PHONY: integration-stalwart

integration-only-mock:
	cd integration && go run github.com/d--j/go-milter/integration/runner -filter '.*' -mtaFilter 'mock' ./tests

.PHONY: only-mock
