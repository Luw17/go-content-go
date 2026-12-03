FROM golang:1.23-alpine AS build
ARG VERSION=3.0.1
ARG TARGETARCH=amd64
WORKDIR /src
RUN apk add --no-cache ca-certificates
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN mkdir -p /runtime/data /runtime/uploads /runtime/backups /runtime/themes /runtime/plugins /tmp-dir \
    && chmod 0750 /runtime/data /runtime/backups \
    && chmod 0755 /runtime/uploads /runtime/themes /runtime/plugins \
    && chmod 1777 /tmp-dir \
    && CGO_ENABLED=0 GOOS=linux GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /runtime/gcg ./cmd/server \
    && ln -s /app/gcg /runtime/server

FROM scratch
WORKDIR /app
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build --chown=65532:65532 /tmp-dir /tmp
COPY --from=build --chown=65532:65532 /runtime/ /app/
USER 65532:65532
ENV GCG_ADDR=:8080 \
    GCG_DB=/app/data/go-content-go.db \
    GCG_UPLOADS=/app/uploads \
    GCG_BACKUPS=/app/backups \
    GCG_THEMES=/app/themes \
    GCG_PLUGINS=/app/plugins
EXPOSE 8080
VOLUME ["/app/data", "/app/uploads", "/app/backups", "/app/themes", "/app/plugins"]
ENTRYPOINT ["/app/gcg"]
