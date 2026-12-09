# xsukax Docker Dashboard

A self-hosted dashboard that discovers Docker containers and their service endpoints automatically. It shows container state and health, then lets you organize and filter what users see through a browser-based administration panel.

**Version 1.0.0** · [GPL-3.0-only](LICENSE) · [Releases](https://github.com/xsukax/xsukax-Docker-Dashboard/releases)

## Features

- Discover running and stopped containers, published port mappings, container network addresses, and host interface addresses.
- Organize services with display names, categories, and icons. Choose a preferred endpoint and override its scheme or path.
- Control visibility globally by IP address or per container, IP address, port, and endpoint.
- Use administrator-only access by default or enable an optional public read-only dashboard.
- Keep settings across container restarts in a dedicated Docker volume.

## Quick start

Use a Linux host with Docker Engine, the Docker Compose plugin (`docker compose`), and BuildKit. Restrict access to the administrator during first-time setup. The first person who can reach a fresh instance can create its administrator account. Set `DASHBOARD_BIND=127.0.0.1` for access from the Docker host or through a local reverse proxy.

### Build from source

```sh
git clone https://github.com/xsukax/xsukax-Docker-Dashboard.git
cd xsukax-Docker-Dashboard
docker compose up -d --build
```

### Use the published image

From the same checkout, add the following line to `.env` to use the versioned GitHub Container Registry image. Use this path after the release image is available.

```dotenv
DASHBOARD_IMAGE=ghcr.io/xsukax/xsukax-docker-dashboard:1.0.0
```

```sh
docker compose pull
docker compose up -d --no-build --pull never
```

Keep `DASHBOARD_IMAGE` in `.env` so future Compose commands use the same image. Docker selects the image variant for the engine's platform. A private package requires `docker login ghcr.io` with an account that can read it.

### Complete setup

1. Open `http://<docker-host>:8787`.
2. Enter your administrator username and a password of at least 12 characters, then select **Create administrator**. Setup closes when this account is saved. Use those credentials to sign in on later visits.
3. Open **Administration** to customize discovery results and dashboard access. Select **Save changes** to apply your edits.

## Architecture support

Version 1.0.0 builds Linux container images and standalone binaries for every Linux CPU family supported by the release's Go toolchain. The shared [platform list](scripts/linux-platforms.txt) includes three 32-bit ARM variants.

| CPU family | Container platforms and binary targets |
| --- | --- |
| x86 | `linux/amd64`, `linux/386` |
| ARM | `linux/arm64`, `linux/arm/v7`, `linux/arm/v6`, `linux/arm/v5` |
| PowerPC | `linux/ppc64le`, `linux/ppc64` |
| IBM Z | `linux/s390x` |
| RISC-V | `linux/riscv64` |
| LoongArch | `linux/loong64` |
| MIPS | `linux/mips`, `linux/mipsle`, `linux/mips64`, `linux/mips64le` |

Choose the target for the host OS and Docker Engine, including the ARM variant or MIPS byte order where applicable. The target needs a compatible Linux kernel and, for containers, a runtime that supports that architecture. A build from source requires a supported Go build host. Release builds use Go 1.26.12 and contain a static binary with no CGO dependency.

Cross-compilation verifies that each target builds. Runtime behavior depends on the host kernel, container runtime, and Docker networking. Linux Docker Engine provides the intended host discovery behavior. On Docker Desktop, the engine runs in a Linux VM, so discovery may differ from the physical host's interfaces.

Standalone Linux archives and `SHA256SUMS` are provided with [tagged releases](https://github.com/xsukax/xsukax-Docker-Dashboard/releases). Download the archive and the checksum file, then verify the archive before extracting it. For example, on ARM64:

```sh
grep -F '  xsukax-docker-dashboard-1.0.0-linux-arm64.tar.gz' SHA256SUMS | sha256sum -c -
tar -xzf xsukax-docker-dashboard-1.0.0-linux-arm64.tar.gz
./xsukax-docker-dashboard-1.0.0-linux-arm64/dashboard --version
```

For a native deployment, run `dashboard collect` and `dashboard` as separate services. Give the collector a Docker Unix socket and write access to the snapshot directory. Give the web service read access to the same snapshot and write access to its private settings directory. Configure `SNAPSHOT_PATH` for both processes and `STATE_PATH` and `LISTEN_ADDR` for the web service.

## Configuration

Set these variables in the shell or in the project directory's `.env` file.

| Variable | Default | Purpose |
| --- | --- | --- |
| `DASHBOARD_IMAGE` | `xsukax-docker-dashboard:local` | Image used by both services. |
| `DASHBOARD_BIND` | `0.0.0.0` | Host IPv4 bind address. Use `127.0.0.1` for a local reverse proxy. |
| `DASHBOARD_PORT` | `8787` | Host HTTP port. |
| `DOCKER_SOCKET` | `/var/run/docker.sock` | Existing host path to the collector's Docker Unix socket. |
| `DISCOVERY_SECONDS` | `10` | Collection interval from 3 to 3600 seconds. |
| `SECURE_COOKIES` | `false` | Set to `true` when browser access uses HTTPS. |

For HTTPS, use a reverse proxy that preserves the original `Host` header and enable secure cookies. The dashboard container reads a discovery snapshot. The separate collector has access to the Docker socket, which grants powerful access to the host even with a read-only mount. See [SECURITY.md](SECURITY.md) before exposing the service.

## Discovery and administration

- Docker Engine metadata supplies published ports, declared container ports, and IPv4 container network addresses. IPv4 wildcard bindings expand to matching host addresses. A service link is a candidate inferred from this data. Reachability depends on the browser's network, routing, and firewall.
- The collector recognizes published and internal endpoints, direct macvlan or ipvlan addresses, and host-network port hints. Port hints rely on the image's declared ports. Shared network namespaces can limit Docker's visibility into an individual container.
- Automatic selection favors a visible web endpoint matching the IP used to open the dashboard. An explicit preference takes priority while visible. Visibility rules affect the dashboard display independently of access to the underlying service.
- Use **Select all** or **Deselect all** under **Global network visibility** or in a container's **IP visibility** and **Port visibility** sections. Globally hidden addresses stay disabled in the container's controls. Select **Save changes** to apply the selections.
- In **IP visibility**, add a custom IPv4 address or domain for a container. Custom addresses follow the same visibility rules and use the container's published ports, or its declared ports when it has no published ports.
- Choose a **Default address** under **IP visibility** to use that address for the container's main dashboard link. The dashboard uses another visible endpoint while the saved address is hidden or unavailable.
- In **Administration**, drag a container in the list, use **Move up** or **Move down**, or choose **Sort A–Z**. Select **Save changes** to apply the order on the dashboard. Services stay grouped by category, and newly discovered containers appear after the saved entries.
- Preferences normally follow a Compose project, service, and replica. For other containers they follow the Docker container name. Global IP rules take priority over per-container rules.

## Persistence and troubleshooting

The `preferences` volume holds administrator credentials and settings. Back it up while the dashboard is stopped. The `discovery` volume is regenerated by the collector. Sessions expire or are cleared on restart. Use a single dashboard instance per preferences volume.

| Symptom | What to check |
| --- | --- |
| Discovery is empty or stale | Run `docker compose logs collector` and check the socket path and Docker access. |
| A service link cannot be opened | Check the endpoint's IP, scheme, port, and reachability from your browser. Use Administration to change the preferred endpoint. |
| Settings disappear after redeployment | Check whether the Compose project name or preferences volume changed. `docker compose down -v` deletes named volumes and resets the dashboard. |

## Development and releases

The project uses the Go standard library and plain HTML, CSS, and JavaScript.

```sh
go test -race ./...
go vet ./...
node --check web/app.js
./scripts/cross-build.sh
```

`./scripts/package-release.sh` creates per-platform Linux archives and `SHA256SUMS` in `dist/`. The [release workflow](.github/workflows/release.yml) runs checks on pushes and pull requests. A pushed tag must match `VERSION` with the `v` prefix. For `v1.0.0`, GitHub Actions publishes the multi-platform image as `:1.0.0` and attaches the binary archives to the GitHub release. Make the registry package public if anonymous pulls are intended.

## License

This release is distributed under the [GNU General Public License, version 3](LICENSE), SPDX `GPL-3.0-only`. The [NOTICE](NOTICE) file preserves prior attribution. Each tagged release provides the corresponding source and build scripts.
