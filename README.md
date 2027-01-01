# docker-warp-relay

> [!NOTE]
> This project was written using AI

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
      # PORT: 4500
      # HOST: engage.cloudflareclient.com
      # SOCKS_PROXY: socks5://proxy.example.com:1080
```