# syntax=docker/dockerfile:1

# ---- build -------------------------------------------------------------
# Runs on the build machine's platform and cross-compiles for the target, so
# multi-arch images build fast without emulation.
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
ARG TARGETOS TARGETARCH
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# Pure-Go dependencies only: no cgo, fully static binary. Templates, styles,
# translations and icons are embedded via go:embed.
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/gopensieve ./cmd/gopensieve

# ---- runtime -----------------------------------------------------------
# No shell, no package manager (docs/en/operations.md). The decision go-git vs.
# git binary (phase 0) determines whether this stays distroless.
FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out/gopensieve /gopensieve
# MPL-2.0, section 3.2: the license travels with the executable form.
COPY LICENSE /LICENSE
LABEL org.opencontainers.image.title="GoPensieve" \
      org.opencontainers.image.licenses="MPL-2.0"
USER nonroot:nonroot
# /data is expected as a bind mount (compose: ./volumes/gopensieve). No VOLUME
# instruction on purpose, so Docker never creates hidden anonymous volumes.
ENV DATA_DIR=/data APP_LISTEN_ADDR=0.0.0.0:8080
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --retries=3 CMD ["/gopensieve", "healthcheck"]
ENTRYPOINT ["/gopensieve"]
CMD ["run"]
