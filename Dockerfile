# Build web and server independently; only the Go binary enters the runtime image.
FROM --platform=$BUILDPLATFORM node:24-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine AS backend
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/desksearch ./cmd/desksearch

FROM --platform=$BUILDPLATFORM alpine:3.23 AS runtime-assets
RUN apk add --no-cache ca-certificates tzdata && addgroup -g 10001 app && adduser -D -H -u 10001 -G app app

# No target-architecture RUN: both architectures build natively without QEMU
# downloads/caches. The static runtime contains no shell or package manager.
FROM scratch
LABEL org.opencontainers.image.source="https://github.com/sixwaaaay/desksearch"
COPY --from=runtime-assets /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=runtime-assets /usr/share/zoneinfo /usr/share/zoneinfo
COPY --from=runtime-assets /etc/passwd /etc/passwd
COPY --from=runtime-assets /etc/group /etc/group
COPY --from=backend /out/desksearch /usr/local/bin/desksearch
USER 10001:10001
EXPOSE 8080
ENTRYPOINT ["desksearch"]
CMD ["serve"]
