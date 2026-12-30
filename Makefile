# `make` builds the program. `make check` is the whole gate; its parts run at the same time with `-j`.
GO := ./scripts/go
PYTHON := python3 -I -B
RENDER := .cache/render
COMMIT := $(shell git describe --always --dirty --abbrev=12 --exclude '*' 2> /dev/null)

.DELETE_ON_ERROR:
.PHONY: build check focus verify fmt vet test race python specs lint coverage examples simulate
build: $(foreach name,helm kustomize,$(RENDER)/$(name).gz $(RENDER)/$(name).sha256)
	$(GO) build -trimpath -buildvcs=false -tags render -ldflags "-X github.com/crmarques/bootwright/internal/cli.Commit=$(COMMIT)" -o bin/bootwright ./cmd/bootwright

# The programs for render_tools.go, from the sources that their go.sum pins (CONTROLLER-90), each with the SHA-256 of what
# is in the .gz. A chart can read the version of Helm, so it is that of the release.
$(RENDER)/helm.%: PROGRAM := helm.sh/helm/v3/cmd/helm
$(RENDER)/helm.%: FLAGS = -X helm.sh/helm/v3/internal/version.version=$(shell $(GO) -C scripts/tools/helm list -m -f '{{.Version}}' helm.sh/helm/v3)
$(RENDER)/kustomize.%: PROGRAM := sigs.k8s.io/kustomize/kustomize/v5

$(RENDER)/%.gz $(RENDER)/%.sha256: scripts/tools/%/go.mod scripts/tools/%/go.sum scripts/go
	CGO_ENABLED=0 $(GO) -C scripts/tools/$* build -trimpath -buildvcs=false -ldflags "-s -w $(FLAGS)" -o $(CURDIR)/$(RENDER)/$* $(PROGRAM)
	gzip --best --no-name --stdout $(RENDER)/$* > $(RENDER)/$*.gz
	sha256sum < $(RENDER)/$* > $(RENDER)/$*.sha256

check: fmt vet lint test python specs examples

# What a landing runs, and what runs once on the landed branch.
focus: check

# One after the other, also with -j: some tests look at times.
verify: check
	@$(MAKE) race

fmt:
	@test -z "$$(gofmt -l cmd internal *.go)" || { gofmt -l cmd internal *.go; echo "run gofmt -w on these files"; exit 1; }

vet:
	@$(GO) vet ./...

lint:
	@$(GO) -C scripts/tools/staticcheck build -o $(CURDIR)/.cache/staticcheck honnef.co/go/tools/cmd/staticcheck
	@.cache/staticcheck ./...

# The limit is only for a test that hangs. Next to other work, the tests need much longer than on a quiet computer.
test:
	@$(GO) test -count=1 -timeout 60m ./...

race:
	@$(GO) test -count=1 -race -timeout 60m ./...

# Each test file in its own process: the module `main` of one extension is not that of another.
python:
	@$(PYTHON) scripts/test-python.py

specs:
	@$(PYTHON) scripts/check-specs.py

# Every shipped example passes `validate`, and the build has its own Helm and Kustomize.
examples: build
	@$(GO) test -count=1 -tags render -run TheBuildHolds ./internal/controller
	@for e in examples/*/; do ./bin/bootwright validate --repository $$e > /dev/null || exit 1; done; echo "the examples are valid"

# Builds the whole example `cloud-platform` against stand-ins of every product. It takes minutes, so `check` does not run it.
# For example: make simulate SCENARIO=build ONLY='StorageCluster/*'
simulate: build
	@$(PYTHON) scripts/simulation/simulate.py $(SCENARIO) --only "$(ONLY)"

coverage:
	@$(PYTHON) scripts/check-specs.py --coverage
