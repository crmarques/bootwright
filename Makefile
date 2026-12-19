GO := ./scripts/go
export GOWORK := off

.PHONY: check test docs-check vet fmt-check lint race focus native verify

check: fmt-check vet lint test docs-check

test:
	$(GO) test -count=1 ./...
	python3 -I -B tests/test_contracts.py
	python3 -I -B tests/test_schema_parity.py
	python3 -I -B tests/test_global_load_balancer.py
	python3 -I -B tests/test_node_networks.py
	python3 -I -B scripts/qualification.py
	python3 -I -B tests/test_acceptance.py
	python3 -I -B tests/test_production.py
	python3 -I -B tests/test_scripts.py
	python3 -I -B tests/test_container_build.py
	python3 -I -B tests/test_service_removal.py
	python3 -I -B tests/test_service_firewall.py
	python3 -I -B tests/test_registry_fill.py
	python3 -I -B tests/test_kubevirt_port.py
	python3 -I -B tests/test_ceph_objects.py
	python3 -I -B tests/test_ceph_replication.py
	python3 -I -B tests/test_ceph_capacity.py
	python3 -I -B tests/test_ceph_proxy.py
	python3 -I -B tests/test_ceph_cephx.py
	python3 -I -B tests/test_ceph_config.py
	python3 -I -B tests/test_ceph_listener_firewall.py
	python3 -I -B tests/test_ceph_packages.py
	python3 -I -B tests/test_ceph_platform_source.py
	python3 -I -B tests/test_installer_proxy.py
	python3 -I -B tests/test_installer_vsphere.py
	python3 -I -B tests/test_managedos_registration_proxy.py
	python3 -I -B tests/test_ceph_transport.py
	python3 -I -B tests/test_machine_key.py
	python3 -I -B tests/test_machine_hardware.py
	python3 -I -B tests/test_machine_addons.py
	python3 -I -B tests/test_adapter_protocol.py
	python3 -I -B tests/test_libvirt.py
	python3 -I -B tests/test_libvirt_port.py
	python3 -I -B tests/test_focus.py
	python3 -I -B tests/test_parallel_work.py
	python3 -I -B tests/test_cross_language.py
	python3 -I -B tests/test_python_guards.py
	python3 -I -B tests/test_pytest_shim.py
	python3 -I -B tests/test_collection_units.py

docs-check:
	python3 -I tests/test_guidance.py

vet:
	$(GO) vet ./...

lint:
	python3 -I scripts/lint

fmt-check:
	@set -eu; formatter="$$($(GO) env GOROOT)/bin/gofmt"; \
	files="$$("$$formatter" -l api internal addons ansible cmd scripts/tools specs)"; \
	if [ -n "$$files" ]; then printf 'Run gofmt on\n%s\n' "$$files"; exit 1; fi

race:
	$(GO) test -count=1 -race ./...

focus:
	python3 -I scripts/focus

NATIVE_TESTS := TestIsolatedRunner|TestEnrollmentTransport|TestPackagePrivateOutputs|TestRHELObservation|TestPreparedRuntime|TestNativeKubeVirt|TestInitialObservationRoles|TestCloudSeeds|TestMetroDelivery|TestSignedDownloads|TestSignedPreparation|TestSignedReleaseImage|TestCatalogVerifyRechecksProvenance
native:
	BOOTWRIGHT_NATIVE=1 $(GO) test -count=1 -run '^($(NATIVE_TESTS))$$' ./internal/runner/ ./internal/controller/ ./internal/cli/ ./internal/providers/ ./internal/renderer/ ./internal/plan/ ./internal/toolpolicy/
	BOOTWRIGHT_NATIVE=1 python3 -I tests/test_guidance.py Guidance.test_rendered_yaml

verify: check race native

.PHONY: wheels build
WHEELS_CACHE ?= $(shell git rev-parse --path-format=absolute --git-common-dir)/../.cache/runtime-wheels
wheels:
	$(GO) run ./scripts/tools/runtimewheels -lock internal/controller/runtimelock/lock.json -dest internal/controller/runtimelock/wheels -cache "$(WHEELS_CACHE)"

CLI_PACKAGE := github.com/crmarques/bootwright/internal/cli
build: wheels
	@set -eu; . ./scripts/build-info; \
	$(GO) build -buildvcs=false -o bin/bootwright \
		-ldflags "-X $(CLI_PACKAGE).buildCommit=$$commit -X $(CLI_PACKAGE).buildSource=$$source -X $(CLI_PACKAGE).buildTag=$$tag" \
		./cmd/bootwright

.PHONY: lifecycle
lifecycle:
	$(GO) run ./scripts/tools/lifecycle > LIFECYCLE.md

.PHONY: container-build
container-build: export CONTAINER_ENGINE ?= $(shell command -v podman || command -v docker)
container-build: export CONTAINER_OUT ?= bin
container-build:
	@./scripts/container-build
