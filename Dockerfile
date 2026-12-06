# syntax=docker/dockerfile:1

# Netrove ships only as this image: one static Go binary on distroless.
# Build:  docker build --build-arg VERSION=0.1.0 -t netrove/netrove .
# Run:    docker run -d -p 8443:8443 -v netrove-data:/data netrove/netrove

ARG GO_VERSION=1.26

FROM --platform=$BUILDPLATFORM golang:${GO_VERSION} AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
ARG TARGETOS TARGETARCH
ARG VERSION=0.0.0-dev
ARG COMMIT=unknown
ARG BUILD_DATE=unknown
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
      -ldflags "-s -w \
        -X github.com/netrove/netrove/internal/buildinfo.Version=${VERSION} \
        -X github.com/netrove/netrove/internal/buildinfo.Commit=${COMMIT} \
        -X github.com/netrove/netrove/internal/buildinfo.BuildDate=${BUILD_DATE}" \
      -o /out/netrove ./cmd/netrove \
 && mkdir -p /out/data

FROM gcr.io/distroless/static-debian12:nonroot
LABEL org.opencontainers.image.title="Netrove" \
      org.opencontainers.image.description="Network configuration backup and change tracking" \
      org.opencontainers.image.source="https://github.com/netrove/netrove" \
      org.opencontainers.image.licenses="Apache-2.0"
COPY --from=build /out/netrove /usr/local/bin/netrove
COPY --from=build --chown=nonroot:nonroot /out/data /data
ENV NETROVE_DATA_DIR=/data \
    NETROVE_LISTEN=:8443
VOLUME ["/data"]
EXPOSE 8443
USER nonroot:nonroot
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD ["/usr/local/bin/netrove", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/netrove"]
CMD ["controller"]
