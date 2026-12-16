# Build the instance UI before compiling the embedded Go binary.
FROM oven/bun:1.2.16 AS bun
FROM node:22-bookworm-slim AS app-ui
COPY --from=bun /usr/local/bin/bun /usr/local/bin/bun
WORKDIR /src/web
COPY web/package.json web/bun.lock ./
RUN bun install --frozen-lockfile
COPY web/ ./
RUN npm run build

FROM golang:1.26.6 AS server
WORKDIR /src/server
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
COPY --from=app-ui /src/server/web/ui/dist/ ./web/ui/dist/
ARG VERSION=2.0.0-dev
ARG TARGETOS=linux
ARG TARGETARCH=amd64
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
