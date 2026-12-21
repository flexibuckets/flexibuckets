# Build the instance UI before compiling the embedded Go binary.
# The UI and Go stages run on the build machine's own platform: the UI bundle is
# the same for every architecture, and Go cross-compiles for TARGETARCH, so an
# arm64 image needs no emulation to build.
FROM --platform=$BUILDPLATFORM oven/bun:1.2.16 AS bun
FROM --platform=$BUILDPLATFORM node:22-bookworm-slim AS app-ui
COPY --from=bun /usr/local/bin/bun /usr/local/bin/bun
WORKDIR /src/web
COPY web/package.json web/bun.lock ./
RUN bun install --frozen-lockfile
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.26.6 AS server
WORKDIR /src/server
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
COPY --from=app-ui /src/server/web/ui/dist/ ./web/ui/dist/
ARG VERSION=2.0.0-dev
# BuildKit sets these from --platform. Without them Go builds for the build machine.
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath \
    -ldflags="-s -w -X main.version=$VERSION" -o /out/flexibuckets ./cmd/flexibuckets

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=server /out/flexibuckets /usr/local/bin/flexibuckets
ENV PORT=3000
EXPOSE 3000
USER nonroot:nonroot
HEALTHCHECK --interval=30s --timeout=5s --start-period=30s --retries=3 \
  CMD ["/usr/local/bin/flexibuckets", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/flexibuckets"]
