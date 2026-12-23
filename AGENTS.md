# Project guide for AI assistants

## Start here

Use this file as the project map. Read only the files relevant to the requested change; do not reread the whole repository by default. Check imports and callers when changing a package, and inspect its tests if present.

## Structure

- `cmd/relay/main.go` wires configuration, UDP listener, relay, and shutdown.
- `internal/config/env.go` reads environment variables and validates ports.
- `internal/relay/relay.go` manages client sessions and forwards packets.
- `internal/session/session.go` owns a client's upstream connection and idle timeout.
- `internal/socks/socks.go` parses `SOCKS_PROXY` and opens SOCKS5 UDP connections.
- `Dockerfile` builds `./cmd/relay`; keep its build target in sync with entry-point changes.
- `.github/workflows/docker.yml` builds the image from the repository root.

## Change guidance

- Keep implementation packages under `internal/`; the supported executable is `cmd/relay`.
- Preserve environment variable behavior:

| Variable name | Optional | Default Value |
| - | - | - |
| `PORT` | Yes | `4500` |
| `HOST` | Yes | `engage.cloudflareclient.com` |
| `SOCKS_PROXY` | Yes | `<none>` |

- Follow existing Go formatting and error-handling conventions. Avoid unrelated restructuring.
- After Go code or package-layout changes, run `go test ./...` and `go vet ./...`.
- For Docker build changes, verify the Docker build target still matches the executable package.
