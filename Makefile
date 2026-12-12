GO := ./scripts/go
export GOWORK := off

.PHONY: check test docs-check vet fmt-check race focus verify

check: fmt-check vet test docs-check

test:
	$(GO) test -count=1 ./...
	python3 -I tests/test_contracts.py

docs-check:
	python3 -I tests/test_guidance.py

vet:
	$(GO) vet ./...

fmt-check:
	@set -eu; formatter="$$($(GO) env GOROOT)/bin/gofmt"; \
	files="$$("$$formatter" -l api internal)"; \
	if [ -n "$$files" ]; then printf 'Run gofmt on\n%s\n' "$$files"; exit 1; fi

race:
	$(GO) test -count=1 -race ./...

focus: check

verify: check race
