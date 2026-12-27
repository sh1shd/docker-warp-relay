FROM --platform=$BUILDPLATFORM golang:alpine AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w" -o /out/warp-relay ./cmd/relay

FROM scratch

COPY --from=builder /out/warp-relay /usr/local/bin/warp-relay

USER 10001:10001
ENTRYPOINT ["/usr/local/bin/warp-relay"]