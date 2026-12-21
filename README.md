# Waystation

A self-hosted private mesh network and personal cloud storage, in one container, managed from a web page.

Every device you own joins a private, encrypted WireGuard network. Services live only on that network, so you
reach your own things from anywhere without exposing a login page to the internet.

> **Status: early.** Accounts, device enrollment, local AI with API keys, the LAN mesh, the Departures Board, Lockers (file storage),
> Wake-on-LAN (Whistle), local HTTPS, NAT traversal (STUN, hole punching), the relay (Signal Box, over UDP and
> WebSocket), device key expiry and ticket QR codes are built. They are tested on loopback and with simulated failures
> only: the NAT test lab and a real phone-hotspot run have not been done. Mesh name resolution, automatic certificates for
> real domains are not built yet. The Android app is written and builds, but has not been run on a phone. See [What works today](#what-works-today) and
> [the threat model](docs/threat-model.md).

> **New here? Follow the [step-by-step installation guide](docs/installation.md)** (Docker Compose or Synology, first sign-in, adding a device, troubleshooting).

## What it can do

**Private network**
- Join your devices (Linux today) into one encrypted WireGuard mesh with a single-use **ticket** or QR code. Devices of one user reach each other; different users stay isolated.
- Direct connections on the same LAN and across NATs (STUN, hole punching), with a relay (**Signal Box**, over UDP or WebSocket) when a direct path is impossible, so it also works behind a Cloudflare Tunnel.
- Device key expiry with a warning and a Renew button, and one-click revoke.
- **Test network** per device: delay range, jitter, packet loss and a good/fair/poor rating for game and desktop streaming.

**Personal cloud**
- **Lockers**: browse, upload (resumable, any size), download, move and delete files in the browser; mount them with WebDAV or `way lockers mount` (rclone).

**Wake-on-LAN (Whistle)**
- Wake a sleeping machine at home from the dashboard or `way whistle`.

**Local AI from anywhere**
- Register your own Ollama server and chat with it from the dashboard. If your PC is asleep, the Station wakes it with Wake-on-LAN first, then streams the reply.
- Create **API keys** (`wsk_…`, shown once, revocable, optional expiry) so other apps can use your local models through an OpenAI-style `/v1/chat/completions`. Asleep PC? The app gets `503` + `Retry-After` and retries.

**Accounts and safety**
- Setup code, admin and user roles, invite-only / open / closed registration, Argon2id passwords, CSRF protection and rate limits.
- **Guest mode** on the sign-in page: a look-around with sample data that never touches the server. An optional **Try the demo** gives a real, limited, self-deleting guest session.
- A threat model with a test behind every protection: [docs/threat-model.md](docs/threat-model.md).

**Run it**
- Make the dashboard yours: a floating **Appearance** button sets light/dark mode, accent color and a wallpaper (15 built in, or add your own). **Settings → About** shows the running version.
- One small container (31 MB), an embedded React dashboard, local HTTPS with its own CA, multi-arch images pushed with one command (`deploy/release.sh`), and optional self-updating.
- Live example, run by the author on a Synology NAS behind Cloudflare: <https://waystation.nookarin.dev>

## Vocabulary

| Term | Meaning |
|---|---|
| **Station** | The hub: control plane, mesh endpoint and dashboard, in one container (`waystationd`) |
| **Rider** | The headless agent on each device (`way`) |
| **Ticket** | Single-use code, valid 10 minutes, that enrolls a device |
| **Departures Board** | The web dashboard |

## Quick start

The short version. For every step in detail, with Synology instructions and troubleshooting, see the [installation guide](docs/installation.md).

```sh
mkdir waystation && cd waystation
curl -O https://raw.githubusercontent.com/nookarin/waystation/main/deploy/compose.yaml
mkdir data && sudo chown 65532:65532 data     # the container runs as an unprivileged user
# edit compose.yaml: set WAYSTATION_PUBLIC_URL to an address your devices can reach, e.g. http://nas.lan:8081
docker compose up -d
docker compose logs waystation | grep setup_code
```

1. Open `http://<your-nas>:8080`. The first page asks for the one-time **setup code** from the log, then lets you
   create the admin account. Until that is done nothing else is available.
2. Click **Add a device**. You get a ticket and the command to run.
3. On the device (Linux today):

   ```sh
   way join wst1.…          # enroll
   sudo way up              # connect (creating the tunnel needs root)
   way status
   ```

Devices of the same user can now reach each other, and every device can reach the Station at `10.77.0.1`.
Devices of *different* users cannot reach each other.

### Ports

Host networking is the default (it is required for Wake-on-LAN later). Every port is configurable.

| Port | Proto | Purpose | Exposure |
|---|---|---|---|
| 8080 | TCP | Departures Board on the LAN (`WAYSTATION_BOARD_ADDR`, `off` = mesh only) | LAN only; non-private clients are refused |
| 8081 | TCP | Control endpoint: enrollment and signed Rider traffic only (`WAYSTATION_CONTROL_ADDR`) | May be public; serves no pages or login |
| 8443 | TCP | Departures Board over HTTPS with the local CA (`WAYSTATION_TLS_ADDR`, `off` = disabled) | LAN only; non-private clients are refused |
| 51820 | UDP | Station WireGuard (`WAYSTATION_WG_PORT`) | Forward this on your router for the fastest remote path |
| 51822 | UDP | Signal Box relay and STUN (`WAYSTATION_RELAY_ADDR`) | Forward this too, or rely on the WebSocket relay |
| 51821 | UDP | Rider WireGuard (`way join --listen-port`) | Devices |
| 8080 | TCP | Departures Board on the mesh address (`WAYSTATION_MESH_BOARD_PORT`) | Mesh only |

Known conflicts: Synology DSM uses 80/443/5000/5001. Change `WAYSTATION_BOARD_ADDR` if 8080 is taken.

## HTTPS and Lockers

**HTTPS.** With no domain configured, the Station creates its own certificate authority and serves the Board on
`https://<station>:8443` (`WAYSTATION_TLS_ADDR`, `off` disables it; `WAYSTATION_TLS_HOSTS` adds names to the certificate).
The certificate carries the Station's IP addresses, so `https://192.168.1.10:8443` verifies once you trust the CA:
**Settings → HTTPS certificate** has the download, the fingerprint to compare, and per-OS steps.

**Lockers.** Each user's files are plain files under `/data/lockers/<user-id>/`; SQLite keeps only metadata, and the
Station rescans disk every 10 minutes (and on demand with **Rescan**), so changes made outside Waystation are picked up.

- **Board:** browse, upload (resumable, in 32 MB chunks), download, rename, move, delete.
- **WebDAV:** `https://<station>:8443/dav/` with your Waystation username and password (for rclone and file apps).
- **rclone mount:** `way lockers mount ~/lockers --user alice` (needs [rclone](https://rclone.org/install/); on Windows
  also [WinFsp](https://winfsp.dev/)). It connects to the Station inside the mesh unless you pass `--url`.
- Downloads are always attachments with a sandboxing CSP, so stored files never run in the dashboard's origin.

**Whistle.** Set a device's MAC address in the Board (it is filled in when a device joins), then press **Wake**, or run
`way whistle <device>`. Only the device's owner and admins can wake it. It needs `network_mode: host`; the Board warns
when the Station looks like it is on a bridge network.

## What works today

| Area | State |
|---|---|
| Setup code, admin account, roles, registration modes (invite-only, open, closed) | Done |
| Argon2id passwords, sessions, CSRF protection, rate limiting, admin password reset | Done |
| Tickets, device enrollment, rename, revoke | Done |
| Signed control channel (Ed25519, replay-protected), live peer updates | Done |
| WireGuard mesh, same-LAN direct tunnels, per-user isolation | Done (Linux Riders) |
| Departures Board (React): devices, Lockers, users, settings; reachable on the LAN and inside the mesh | Done |
| Lockers: file browser, resumable uploads (tus), WebDAV, `way lockers mount` (rclone), disk reconciliation | Done (not yet tried on a Synology) |
| Whistle (Wake-on-LAN) from the Board and `way whistle` | Done (needs host networking) |
| **Test network** on each device: delay range, jitter, packet loss and a good/fair/poor rating for game and desktop streaming (delay, jitter and loss only; bandwidth is not measured) | Done |
| **Appearance** button (bottom-right corner of every page): light/dark mode, accent color, 15 built-in wallpapers or your own images (kept in the browser), fade and blur | Done |
| **Settings → About** shows the running Station version, to confirm an update | Done |
| Local AI: chat with Ollama on a PC at home, waking it with Wake-on-LAN first (admin only) | Done; see [Local AI](#local-ai) |
| API keys (`wsk_`) so other apps can use your local AI through an OpenAI-style `/v1` (admin creates them) | Done; see [Local AI](#local-ai) |
| **Guest mode** button: a browser-only look-around with sample data, every action switched off | Done; see [Demo mode](#demo-mode) |
| **Try the demo** button: a limited guest session with no account (`WAYSTATION_DEMO=true`, off by default) | Done; see [Demo mode](#demo-mode) |
| Published image on ghcr.io (`deploy/release.sh`), opt-in self-updating (`deploy/compose.autoupdate.yaml`) | Done; see [Publishing the image yourself](#publishing-the-image-yourself) |
| HTTPS with a Station-generated local CA | Done |
| TOTP, passkeys, device key expiry, admin approval | Planned |
| Lockers sharing, trash, quotas | Planned |
| STUN / NAT traversal, Signal Box relay, mesh DNS | Planned |
| Automatic certificates for your own domain (ACME DNS-01) | Planned |
| Android app (`android/`): scan a ticket, VPN toggle, Board in a pinned-CA WebView | Written, builds; not yet tried on a phone |
| Windows / macOS Riders | Planned |

### Important limitations right now

- **The control endpoint is plain HTTP**, and the Board also answers on plain HTTP on the LAN (HTTPS is on port 8443,
  see [HTTPS and Lockers](#https-and-lockers)). Use plain HTTP only on a network you trust. Session cookies
  get the `Secure` flag when served over TLS or when `WAYSTATION_SECURE_COOKIES=true` (for example behind a reverse
  proxy that terminates TLS). Peer-list integrity does not depend on TLS: everything the Station sends a Rider is signed
  with a key the Rider pinned from its ticket. A ticket is a secret, so do not send it over an untrusted network.
- **Riders are Linux-only** for now (the tunnel needs a TUN device and root).
- **Direct connections only.** Devices behind different NATs cannot reach each other until NAT traversal lands.
- Cross-user isolation currently works by never telling a device about other users' keys; Rider-side enforcement
  comes with the Routes feature.

## Security model

- Private keys are generated on the device that uses them and never leave it. The Station stores only public keys.
- Only the control endpoint is meant to face the internet. It serves no login, registration or dashboard.
- The Board refuses clients outside private address space (override with `WAYSTATION_ALLOW_PUBLIC_CLIENTS`; don't).
- The container runs unprivileged on `distroless/static:nonroot`, needs no capabilities, and never touches the Docker socket.
- All input parsers are fuzzed (`make fuzz`).

Report vulnerabilities privately to the repository owner rather than in a public issue.

## Publishing the image yourself

No CI is needed to ship a release. From a machine with Docker (Docker Desktop is fine):

```sh
docker login ghcr.io               # once; user = your GitHub name, password = token with write:packages
bash deploy/release.sh 1.1.0       # vet + tests, then pushes :1.1.0 and :latest for amd64 and arm64
```

Then pull `ghcr.io/nookarin/waystation:1.1.0` in Synology Container Manager (make the package public, or log the NAS in to ghcr.io).
Pinned version tags let you roll back a bad update. On Linux or macOS, `make release VERSION=1.1.0` does the same.

### First run on a NAS: two common errors

- `open /data/waystation.db: permission denied`: the container runs as user `65532`, so give it the data folder: `sudo chown -R 65532:65532 ./data`. Create the folder yourself first, or Docker makes it root-owned.
- `listen tcp :8080: bind: address already in use`: with host networking the container uses the NAS's own ports and something else has 8080. Set `WAYSTATION_BOARD_ADDR: ":18080"` and `WAYSTATION_CONTROL_ADDR: ":18081"` under `environment:`.

In Container Manager the image is the `image:` line of `compose.yaml` (pin a version such as `ghcr.io/nookarin/waystation:1.1.0`), then stop the project and **Build** it again. To check that the update took, open **Settings**: the **About** card shows the running version.

### Updating the NAS

Two ways, pick one:

- **By hand (default).** Run `bash deploy/release.sh 1.1.1` on your PC, then in Container Manager change the image tag (or press **Pull** for `:latest`) and rebuild the project. Pin a version tag so you can roll back.
- **Self-updating (opt-in).** Add `deploy/compose.autoupdate.yaml` to the project. A helper container (Watchtower) checks the registry every day at 04:00, pulls a newer `:latest` and restarts Waystation. Change the time with `WAYSTATION_UPDATE_SCHEDULE` in `.env`.

  ```
  docker compose -f compose.yaml -f compose.autoupdate.yaml up -d
  ```

  The helper needs the Docker socket (root-equivalent on the NAS), so it is a separate file and Waystation itself never gets it. Updates are unattended and the database only migrates forward: back up `./data` now and then, and read the notes at the top of the file first.

## Local AI

Use the AI model on your home PC from anywhere, through your Waystation. Sign in as admin, open the **AI** tab, add the PC, and chat.
If the PC is asleep, the Station sends a Wake-on-LAN packet (Whistle), waits until Ollama answers, then streams the reply.

Set up the PC once:

1. Install [Ollama](https://ollama.com) and pull a model (`ollama pull llama3.2`).
2. Make Ollama listen on the network: set the environment variable `OLLAMA_HOST=0.0.0.0` and restart it. Allow port 11434 through the PC's firewall
   **from your LAN only**. Do not forward this port on your router.
3. Turn on Wake-on-LAN in the PC's BIOS and network adapter settings, and note its MAC address.
4. In the AI tab, add the PC's LAN address (for example `http://192.168.1.50:11434`) and MAC. Give the PC a fixed address or DHCP reservation.

Notes:

- Admin only. Demo guests and ordinary users cannot use it. The Station only connects to **private LAN addresses** (loopback, public and
  link-local addresses are refused, also after name resolution) and forwards only two Ollama calls: the model list and chat.
- The Station needs host networking (like Whistle) so it can reach your LAN and send the wake packet.
- Through a Cloudflare Tunnel the wake runs as short status checks (up to 3 minutes), then the reply streams. A very slow first token can still be cut
  off by the tunnel's timeout.
- Chats are not stored by Waystation. Limits: 30 chats and 6 wake packets per minute, 4 chats at once, 512 KB per request.

### API keys for other apps

Apps that speak the OpenAI format (Open WebUI, Continue, phone chat apps, scripts) can use your local AI too. In the AI tab, **Create API key**
(name, which AI server, optional expiry). The key starts with `wsk_` and is shown **once**; Waystation keeps only a hash. In the app, set:

- Base URL: your Waystation address plus `/v1` (shown in the AI tab, for example `https://waystation.nookarin.dev/v1`)
- API key: the `wsk_...` key; model: any model listed by `GET /v1/models`

```sh
curl https://waystation.nookarin.dev/v1/chat/completions \
  -H "Authorization: Bearer wsk_..." -H "Content-Type: application/json" \
  -d '{"model":"llama3.2:3b","messages":[{"role":"user","content":"Hello"}]}'
```

- A key opens only `GET /v1/models` and `POST /v1/chat/completions` (text only, streaming supported) for the one AI server it was made for. It cannot
  open the dashboard or any other route, and a signed-in browser session does not work on `/v1`.
- **If the PC is asleep**, the first request wakes it and the app gets `503` with `Retry-After: 15`. Retry after about 15 seconds. At most one wake
  packet per AI server every 45 seconds.
- Revoke a key in the AI tab and it stops working at once. Treat a key like a password: anyone who has it can use your PC's compute and wake it.
  Limits: 60 requests per minute per key; 20 wrong keys per minute from one address are throttled.

## Demo mode

The sign-in page always has a **Guest mode** button. It is a look-around that runs only in the browser: it shows sample data, makes no request to the Station, creates no session, and every action is switched off. **Try the demo** (when `WAYSTATION_DEMO` is on) is different: a real, limited guest session.

The sign-in page always has a **Guest mode** button. It is a look-around that runs only in the browser: it shows sample data, makes no request to the Station, creates no session, and every action is switched off. **Try the demo** (below, when `WAYSTATION_DEMO` is on) is different: a real, limited guest session.

For a public showcase instance, set `WAYSTATION_DEMO=true`. The sign-in page then shows **Try the demo**, which opens a
throwaway guest session with no username or password. It is a deliberate hole in sign-in, so it is tightly limited:

- Off unless the variable is set, and unavailable until the admin account exists.
- A guest is never an admin and has no password (password and WebDAV sign-in always refuse it).
- Routes are closed to guests by default. A guest can use only Lockers: list, download, delete, move, new folder and
  small uploads (2 MB per file, 10 MB and 100 entries in total). Devices, tickets, users, invites, settings, rescans and
  resumable uploads return 403.
- Each guest has its own empty locker. Guests and their files are deleted 2 hours after they start.
- At most 25 live guests at once, and 5 new guests per client address per hour.

The Board still refuses non-private clients unless `WAYSTATION_ALLOW_PUBLIC_CLIENTS=true`, so a public demo needs that
too (see [Publishing under a URL prefix](#publishing-under-a-url-prefix-reverse-proxy--cloudflare-tunnel)).
Guest starts are written to the server log; there is no audit log yet.

## Development

```sh
go test ./...            # unit + in-process end-to-end tests
make fuzz                # short fuzz run
make integration         # Phase 1 acceptance test; needs root, network namespaces and TUN
make web                 # build the dashboard (needs Node 20+); it is embedded into waystationd
make build               # web + bin/waystationd and bin/way (pure Go, no CGO)
make docker
```

The integration test enrolls three devices owned by two users in separate network namespaces, with real WireGuard
tunnels, and checks reachability, isolation and revocation.

### Layout

```
cmd/waystationd   Station        cmd/way   Rider CLI
internal/         accounts, board, control, devices, identity, lockers, mesh, netutil, rider, routes,
                  station, store, tickets, tlsmgr, whistle
mobile            Go networking core for Android (gomobile)
android/          Android app (Kotlin, Compose); see android/README.md
web/app           Departures Board source (React + TypeScript + Vite)
web/dist          its build output, embedded into the binary (not committed; `make web` creates it)
deploy/           Dockerfile, compose.yaml
test/integration  root-only mesh tests
```

## License

[AGPL-3.0](LICENSE)

## Publishing behind a reverse proxy or Cloudflare Tunnel

Waystation can be served at `https://waystation.nookarin.dev` (its own subdomain, the recommended form) behind a proxy that terminates TLS. It can also run under a path of a shared hostname, see `WAYSTATION_BASE_PATH` below.

```sh
docker compose -f compose.yaml -f compose.public.yaml up -d
```

| Setting | Purpose |
|---|---|
| `WAYSTATION_BASE_PATH` | Leave unset on a subdomain. Only for a path such as `/waystation` on a shared hostname: Waystation is then served under the prefix, requests without it still work (LAN use is unchanged), and cookies are scoped to the prefix. Set `WAYSTATION_SECURE_COOKIES=true` either way, but note that with a prefix the flag applies only to requests that arrive through it. |
| `WAYSTATION_PUBLIC_URL=https://waystation.nookarin.dev` | Embedded in tickets. Riders append `/control/v1/...`. |
| `WAYSTATION_SECURE_COOKIES=true` | Required when TLS ends at the proxy. Applies to requests that arrive through the prefix; plain LAN requests to `http://nas:18080/` get a normal (non-Secure, path `/`) cookie so you can still sign in there. |
| `WAYSTATION_ALLOW_PUBLIC_CLIENTS=true` | Lifts the LAN-only rule on the Board. **This puts the login page on the internet.** First-run setup stays LAN-only (see below). |
| `WAYSTATION_DEMO=true` | Adds a **Try the demo** button to the sign-in page: one click gives a throwaway guest session with no account. Off by default. A guest is never an admin, sees only Lockers (2 MB per file, 10 MB and 100 entries in total), cannot use Devices, tickets, users or settings, and is deleted with its files after 2 hours. At most 25 guests exist at once, and one client address can start 5 per hour. Needs the admin account to exist. |
| `WAYSTATION_CLIENT_IP_HEADER=CF-Connecting-IP` | Real client address for rate limits. |
| `WAYSTATION_TRUSTED_PROXIES=172.18.0.2/32` | **Must be set** when the header is. Only these peers may set it (default: loopback only). Use the single address of your `cloudflared` container (a `/32`): `docker inspect <cloudflared-container> --format '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}'`. Without it, the header is ignored and every internet client shares one rate-limit bucket. |

**Check it works.** `waystationd` logs a loud `WARN` at startup if `WAYSTATION_CLIENT_IP_HEADER` is set but `WAYSTATION_TRUSTED_PROXIES` is empty.
If the header arrives from a peer that is not trusted, it logs `client IP header present from untrusted peer <ip>; check WAYSTATION_TRUSTED_PROXIES`
(at most once every 10 minutes); put that `<ip>` (as a `/32`) in `WAYSTATION_TRUSTED_PROXIES`. A container's address can change when it is
recreated, so re-check after recreating `cloudflared`.

**First-run setup is local only.** `POST /api/setup` is refused (403, "setup is only available from the local network") unless the request comes
from a private address and carries no proxy header (`CF-Connecting-IP`, `CF-Ray`, `X-Forwarded-For`, `Forwarded`, `X-Real-IP`). This holds even
with `WAYSTATION_ALLOW_PUBLIC_CLIENTS=true` and a wrong `WAYSTATION_TRUSTED_PROXIES`. Create the admin account at `http://<your-nas>:18080/` on your
LAN before (or without) publishing; visitors through the tunnel just see the sign-in page.

`deploy/cloudflared.example.yml` shows the two ingress rules to add to your existing tunnel: `waystation.nookarin.dev` paths under `/control/` to port 18081, and everything else on that hostname to port 18080 (change them with `WAYSTATION_BOARD_PORT` and `WAYSTATION_CONTROL_PORT` in a `.env` file). Keep your other project's rules.

WireGuard (UDP 51820) cannot travel through a Cloudflare Tunnel, so remote devices reach the Station through the **Signal Box** over WebSocket
(see "Connecting through NAT and the Signal Box" below). `compose.public.yaml` already advertises only that transport. Throughput is lower than a
direct tunnel and is subject to Cloudflare's terms; devices on the same LAN still connect directly.

## Connecting through NAT and the Signal Box

Devices try the fastest path that works, automatically:

1. **Same LAN:** devices on one subnet connect directly.
2. **Direct across NAT:** each device learns its public address with STUN (answered by the Station itself on the Signal Box UDP port, no third-party
   service) and reports it. The Station sends every device the others' addresses at the same moment, and both sides probe each other, which opens
   the NAT mappings (hole punching). A probe that is answered from the peer's own address proves a two-way path and moves the tunnel to direct.
3. **Signal Box relay:** when no direct path works, WireGuard packets are forwarded by the Station. They are already end-to-end encrypted between the
   two devices, so the Signal Box cannot read them. A tunnel starts on the relay so it works immediately, then upgrades to direct if it can, and falls
   back to the relay if a direct path stops answering. The dashboard shows `direct` or `relayed` per device.

The relay has two transports, and a device uses UDP first, then WebSocket:

| Transport | Port | Use |
|---|---|---|
| UDP | 51822/UDP (`WAYSTATION_RELAY_ADDR`, `off` disables) | Fast. Forward it on your router, or run a standalone Signal Box on a VPS and point `WAYSTATION_RELAY_UDP_ADVERTISE` at it. Also answers STUN. |
| WebSocket | `/control/v1/relay` on the control endpoint (`WAYSTATION_RELAY_WS`) | Works wherever the control endpoint does, including behind a Cloudflare Tunnel. |

The relay only forwards between a user's own devices and the Station (the same rule as the network map), checks each device's signed identity,
rejects replays, drops a device the moment it is revoked, and limits every device to `WAYSTATION_RELAY_RATE_KB` KiB/s (default 4096).
`WAYSTATION_WG_ENDPOINT=off` tells devices not to try the Station's WireGuard port directly (for a Station behind a tunnel).

Behind a proxy or tunnel such as `cloudflared`, set `WAYSTATION_CLIENT_IP_HEADER` and `WAYSTATION_TRUSTED_PROXIES` as described above. The
WebSocket relay limits connection attempts per client address, and without them every device appears to come from the proxy and shares one
budget, so many devices reconnecting at once (after a Station restart) would be turned away with HTTP 429 and have to back off.
