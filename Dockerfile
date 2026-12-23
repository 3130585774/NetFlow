# Standalone multi-stage Dockerfile for CI / registry builds:
#   docker build --target node   -t netflow/node:latest .
#   docker build --target center -t netflow/center:latest .
#   docker build --target client -t netflow/client:latest .

FROM --platform=$BUILDPLATFORM golang:1.27 AS builder
ARG TARGETOS=linux
ARG TARGETARCH=amd64
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY pkg ./pkg
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -ldflags "-s -w" -o /out/netflow-center ./cmd/center && \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -ldflags "-s -w" -o /out/netflow-node ./cmd/node && \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -ldflags "-s -w" -o /out/netflow-client ./cmd/client

FROM scratch AS node
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=builder /out/netflow-node /usr/local/bin/netflow-node
WORKDIR /app
EXPOSE 19100/tcp 19443/tcp 19444/udp 19101/tcp
ENTRYPOINT ["/usr/local/bin/netflow-node"]

FROM scratch AS center
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=builder /out/netflow-center /usr/local/bin/netflow-center
COPY web/dist /app/web/dist
WORKDIR /app
EXPOSE 18000/tcp
ENTRYPOINT ["/usr/local/bin/netflow-center"]

FROM scratch AS client
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=builder /out/netflow-client /usr/local/bin/netflow-client
WORKDIR /app
ENTRYPOINT ["/usr/local/bin/netflow-client"]
