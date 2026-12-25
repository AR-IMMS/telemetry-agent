# syntax=docker/dockerfile:1
FROM golang:1.26.12-bookworm AS builder
ARG TARGETARCH=amd64
ARG COLLECTOR_VERSION=0.2.2
WORKDIR /src
ENV CGO_ENABLED=0
RUN --mount=type=cache,target=/go/pkg/mod,sharing=locked \
    --mount=type=cache,target=/root/.cache/go-build,sharing=locked \
    GOMAXPROCS=2 GOFLAGS=-p=2 go install go.opentelemetry.io/collector/cmd/builder@v0.165.0
COPY builder-config.yaml smoke.yaml ./
COPY components/ ./components/
RUN --mount=type=cache,target=/go/pkg/mod,sharing=locked \
    --mount=type=cache,target=/root/.cache/go-build,sharing=locked \
    cd components && go mod tidy && cd /src \
    && GOMAXPROCS=2 GOFLAGS=-p=2 builder --config=builder-config.yaml --skip-compilation \
    && cd _build \
    && go get golang.org/x/net@v0.64.0 \
    && go mod tidy \
    && GOOS=linux GOARCH=${TARGETARCH} GOMAXPROCS=2 GOFLAGS=-p=2 go build -trimpath -tags grpcnotrace -ldflags="-s -w" -o ar-imms-otelcol .
RUN ./_build/ar-imms-otelcol --version | grep -F "version ${COLLECTOR_VERSION}" \
    && ./_build/ar-imms-otelcol components | tee /tmp/components.txt \
    && grep -F 'mongodb' /tmp/components.txt \
    && ./_build/ar-imms-otelcol validate --config=smoke.yaml
RUN --mount=type=cache,target=/go/pkg/mod,sharing=locked \
    --mount=type=cache,target=/root/.cache/go-build,sharing=locked \
    if [ "${TARGETARCH}" = "amd64" ]; then cd _build && GOOS=windows GOARCH=amd64 GOMAXPROCS=2 GOFLAGS=-p=2 go build -trimpath -tags grpcnotrace -ldflags="-s -w" -o ar-imms-otelcol.exe .; fi
RUN mkdir -p /out \
    && tar -C _build -czf /out/ar-imms-otelcol_${COLLECTOR_VERSION}_linux_${TARGETARCH}.tar.gz ar-imms-otelcol \
    && cd /out \
    && sha256sum ar-imms-otelcol_${COLLECTOR_VERSION}_linux_${TARGETARCH}.tar.gz > ar-imms-otelcol_${COLLECTOR_VERSION}_linux_${TARGETARCH}.tar.gz.sha256 \
    && if [ "${TARGETARCH}" = "amd64" ]; then tar -C /src/_build -czf /out/ar-imms-otelcol_${COLLECTOR_VERSION}_windows_amd64.tar.gz ar-imms-otelcol.exe && sha256sum ar-imms-otelcol_${COLLECTOR_VERSION}_windows_amd64.tar.gz > ar-imms-otelcol_${COLLECTOR_VERSION}_windows_amd64.tar.gz.sha256; fi

FROM scratch AS artifact
COPY --from=builder /out/ /

FROM debian:bookworm-slim AS runtime
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates \
    && rm -rf /var/lib/apt/lists/*
COPY --from=builder /src/_build/ar-imms-otelcol /usr/local/bin/ar-imms-otelcol
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/ar-imms-otelcol"]
