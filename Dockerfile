FROM golang:1.23-alpine AS build
ARG VERSION=3.0.1
ARG TARGETARCH=amd64
WORKDIR /src
RUN apk add --no-cache ca-certificates
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN mkdir -p /runtime/data/uploads /runtime/data/backups /runtime/data/themes /runtime/data/plugins /tmp-dir \
    && chmod 0750 /runtime/data /runtime/data/backups \
    && chmod 0755 /runtime/data/uploads /runtime/data/themes /runtime/data/plugins \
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
    GCG_DATA_DIR=/app/data
EXPOSE 8080
VOLUME ["/app/data"]
ENTRYPOINT ["/app/gcg"]
