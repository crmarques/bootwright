ARG GO_IMAGE=docker.io/library/golang:1.26.11-trixie@sha256:f9e99477a80ccd7adfb69780510b22c7249ce9169885f18aa762cd886e75e018

FROM ${GO_IMAGE} AS build
WORKDIR /src
COPY . .

ARG BOOTWRIGHT_COMMIT
ARG BOOTWRIGHT_SOURCE
ARG BOOTWRIGHT_TAG

RUN --mount=type=secret,id=build-env \
    --mount=type=secret,id=proxy-ca \
    --mount=type=cache,id=bootwright-module-downloads,target=/go/pkg/mod/cache/download \
    --mount=type=cache,id=bootwright-cli-build,target=/root/.cache/go-build \
    --mount=type=cache,id=bootwright-runtime-wheels,target=/root/.cache/bootwright-runtime-wheels \
    set -eu; \
    if test -s /run/secrets/build-env; then \
        while IFS= read -r setting; do export "$setting"; done </run/secrets/build-env; \
    fi; \
    if test -s /run/secrets/proxy-ca; then \
        cat /etc/ssl/certs/ca-certificates.crt /run/secrets/proxy-ca >/tmp/ca-bundle.pem; \
        export SSL_CERT_FILE=/tmp/ca-bundle.pem GIT_SSL_CAINFO=/tmp/ca-bundle.pem; \
    fi; \
    ./scripts/go mod download; \
    ./scripts/go mod verify; \
    CGO_ENABLED=0 GOPROXY=off GOFLAGS="-mod=readonly -trimpath" \
        make build WHEELS_CACHE=/root/.cache/bootwright-runtime-wheels; \
    rm -f /tmp/ca-bundle.pem; \
    ./bin/bootwright --help >/dev/null; \
    if test -n "$BOOTWRIGHT_COMMIT"; then \
        test "$(./bin/bootwright version | awk '$1 == "Commit" {print $2}')" = "$BOOTWRIGHT_COMMIT"; \
    fi

FROM scratch AS binary
COPY --from=build /src/bin/bootwright /bootwright
