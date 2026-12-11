# docker-warp-relay

A Cloudflare WARP relay running in a Docker container.

## Usage (Docker Compose)

```yaml
services:
  warp-relay:
    image: ghcr.io/sh1shd/docker-warp-relay:latest
    restart: unless-stopped
    ports:
      - "4500:4500/udp"
    # environment:
      # SRC_PORT: "4500"
      # DST_HOST: engage.cloudflareclient.com
      # DST_PORT: "4500"
      # SOCKS_PROXY: socks5://proxy.example.com:1080
      # BANDWIDTH_LIMIT: "10"
```

    `BANDWIDTH_LIMIT` is an aggregate limit shared by both directions. A bare
    number is interpreted as Mbps, so `10` means 10 Mbps. Optional suffixes are
    `bps`, `kbps`, `Mbps`, and `Gbps`. Unset or `0` disables limiting.