# Waystation threat model

Status: written for Phase 3 (NAT traversal and the Signal Box), PRD v0.2 section 6.1. It covers the whole system but goes deepest
on what Phase 3 added. Each mitigation names the code or test that enforces it, so a claim here can be checked.
Update this file in the same change as any change to the trust boundaries below.

## What we protect

| Asset | Why it matters |
|---|---|
| Device private keys (WireGuard, Ed25519) | Possession is a device's identity. They are generated on the device and never leave it. |
| Mesh traffic content | Files, Lockers traffic and anything else sent over the tunnel. |
| Lockers contents (`/data/lockers/<user-id>/`) | Users' files. |
| Account credentials, sessions, the setup code | Control of the Station. |
| Isolation between users (ACL-1) | One user's devices must never see or reach another's. |

## Actors and trust

- **The Station operator** (admin) controls the Station and therefore the directory of devices and keys. A compromised or malicious Station
  can enrol devices of its own choosing. This is the "hub compromise" risk in the PRD and is **not** defended against here: the Station is the
  root of trust. Device-signed enrolment and admin approval (DEV-6) reduce it later.
- **Authenticated users** are semi-trusted: they can only affect their own devices and files.
- **Enrolled devices** are trusted only as far as their owner is. A stolen device is contained by revocation (DEV-4) and key expiry (DEV-5).
- **The network** is hostile: on-path attackers, spoofed UDP sources, scanners, and the open internet in front of the control endpoint and the
  Board (the Board is published on purpose at the owner's request).
- **A relay or tunnel provider** (the Station's Signal Box, or Cloudflare in front of it) is honest-but-curious at most.

## Trust boundaries

1. Internet to the control endpoint (`/control/v1/*`, including the Signal Box over WebSocket).
2. Internet to the Signal Box UDP port (also answers STUN).
3. Internet to the Board when published (login, WebDAV, uploads).
4. Station to each device over WireGuard (direct or relayed).
5. Device to device over WireGuard (direct or relayed).
6. Station to disk (SQLite metadata, Locker files).

## Threats and mitigations

### Signal Box (Phase 3)

| # | Threat | Mitigation | Evidence |
|---|---|---|---|
| R1 | The relay reads tunnel traffic | It only forwards WireGuard ciphertext; keys are held by the two devices (NET-7). It never sees plaintext or session keys. | `internal/signalbox` has no crypto beyond identity checks; `mesh.TestTunnelWorksThroughTheRelayAlone` |
| R2 | An unenrolled party uses the relay | Every session starts with a signed Hello checked against the enrolled device's Ed25519 key. | `TestHelloRejections`, `TestSignalBoxRejectsStrangersAndForgedIdentities` |
| R3 | Replaying a captured Hello | Timestamp window (+-60 s) and a nonce table (capped at 100,000 entries; a full table refuses new Hellos rather than forgetting nonces). Nonces are stored only after the signature verifies. | `TestHelloRejections` (replay, stale, future) |
| R4 | One user's device relays to another user's (ACL-1 bypass) | `MayRelay` applies the same per-user rule as netmaps, per packet, from a snapshot refreshed on every device change. | `TestSignalBoxRelaysOnlyBetweenOneUsersDevices`, `TestRelayDeliversAndEnforcesACL` |
| R5 | Claiming the Station's relay identity (found in review: the Station's WireGuard key is in every netmap, so an enrolled user could register a device carrying it and take the Station's place on the relay, cutting every device off from the Station and relaying as it) | Three independent layers. (1) Enrolment refuses the Station's WireGuard and signing keys (`devices.Reserve`). (2) The relay's device snapshot skips the Station's key whatever the table holds. (3) The Station's in-process session is pinned: no socket Hello can replace it, it is never registered by cookie, and it is exempt from idle expiry and rechecks. | `TestNoDeviceCanEnrolWithTheStationsKey` (fails without layer 1), `TestPinnedSessionCannotBeReplacedByHello`, `TestStationIdentityCannotBeClaimedOverTheWire` |
| R6 | Spoofing UDP datagrams as another device | Data frames carry a random 64-bit session cookie issued in HelloOK. A guessed cookie goes nowhere. Even an injected packet only reaches the target as an unauthenticated WireGuard message, which WireGuard drops. | `TestUDPRejectsWrongCookieAndUnenrolled` |
| R7 | A revoked or expired device keeps relaying | `Recheck` runs on every device change and a sweeper handles expiry by the clock. The client is told (a Reject frame), because UDP has no disconnect. | `TestRevokedDeviceLosesRelay`, `TestRevokedUDPClientLearnsImmediately`, `TestDeviceKeyExpiryAndRenewal` |
| R8 | Resource exhaustion through the relay | Per-device token bucket (default 4 MiB/s, burst 1 MiB; REL-4), session cap (4096), 2 KiB payload cap, non-blocking delivery (a slow reader loses packets, it cannot stall others), idle expiry. Hello is guarded in layers, because UDP source addresses can be forged: a cheap check that the key is enrolled comes first (unknown keys get a 2-byte reject and touch no table); then a per-address limit whose table is swept at most once a second, never per packet; then a **per-device** limit (1/s, burst 5) before the signature check. The per-device budget has two parts, because a device's WireGuard key is sent in clear in its Hello and so is known to any observer: a generous cap on signature checks (200/s, bounding CPU), charged before verifying, and a tight limit on accepted Hellos (1/s, burst 5), charged only **after** a signature verifies. Forged Hellos therefore cannot use up the budget the real device needs, and one enrolled device cannot fill the shared 100,000-entry replay table. **Residual:** a sustained flood above 200 forged Hellos per second for one key can still starve that device's UDP logins; it then uses the WebSocket relay or a direct path. | `TestRateLimitPerDevice`, `TestMaxSessions`, `TestHelloLimiter`, `TestHelloIsRateLimitedPerDevice`, `TestUnknownKeyHellosDoNotTouchTheAddressTable`, `TestFullLimiterTableIsSweptAtMostOncePerSecond` |
| R9 | Amplification or reflection through STUN | A Binding request is about 20 bytes and the reply about 40, so roughly 2x, to the (possibly forged) source address. Replies are limited to a trickle per source (5/s, burst 10), so the relay port is a poor reflector. **Residual:** a forged source still gets up to that trickle, as with any public STUN server. | `STUNReply`, `TestSTUNRepliesAreRateLimitedPerSource` |
| R9b | Anyone who sees a session cookie (it travels in clear over UDP) steers or hijacks a device's relayed stream | The reply address only moves once every 5 s per session, so an observer cannot keep redirecting the stream at a third party. Everything relayed is still WireGuard ciphertext, so this is denial of service or reflection, never disclosure or injection. **Residual:** per-packet authentication of the relay framing is not implemented; the WebSocket transport (TLS) does not have this exposure. | `TestSessionAddressCannotBeSteeredRepeatedly` |
| R10 | A device steers the Station's (or its peers') probes at a victim | Reported endpoints are chosen by the device. The Station drops loopback, link-local, multicast and unspecified candidates. A probe is 9 bytes, the interval backs off to once a minute, and only the device's own user's peers are told its endpoints. **Residual:** a malicious enrolled device can aim a trickle of small UDP packets from its peers' machines at a third party. | `station.candidates`, `PathManager` backoff |
| R11 | A spoofed probe acknowledgement moves a peer onto an attacker's path | An ack only counts if it echoes a random token we sent and comes from the address we probed. Even then WireGuard authenticates every packet, so an impostor cannot complete a handshake; the peer falls back to the relay after `DirectGrace`. The attacker can only cause flapping, not read or inject traffic. | `PathManager.onAck`, `TestUnreachableCandidateStaysOnRelay`, `TestDirectPathFailsOverToRelay` |
| R12 | Metadata exposure | The Station (and Cloudflare, if used) learns which devices talk, when, how much, and their public IPs. **Residual and inherent to a relay;** payloads stay encrypted. | n/a |
| R13 | WebSocket relay abused through Cloudflare | Same Hello, ACL and rate limits as UDP. Client IP for the Hello limiter comes from `CF-Connecting-IP` only when the peer is in `WAYSTATION_TRUSTED_PROXIES`. Throughput is bounded by Cloudflare's own limits and terms. | `TestWebSocketEndToEnd` |

### Device keys (DEV-4, DEV-5)

| # | Threat | Mitigation | Evidence |
|---|---|---|---|
| K1 | A stolen device keeps access | Revocation takes effect for control, netmaps, the Station's WireGuard peers and the relay. | `TestEnrollmentNetmapACLAndRevocation`, `TestSignalBoxRelaysOnlyBetweenOneUsersDevices` |
| K2 | A forgotten device keeps access forever | Keys expire (default 180 days, `WAYSTATION_DEVICE_KEY_DAYS`). An expired device is removed from netmaps and the relay and refused on the control channel; the owner renews it in the Board. An admin can turn expiry off per device. | `TestDeviceKeyExpiryAndRenewal`, `TestOnlyAdminsCanSwitchExpiryOff`, `TestDeviceExpiryMigrationBackfills` |
| K3 | A revoked device is re-activated by "renew" | `Renew` only touches non-revoked devices. | `TestRenewRefusesRevokedAndUnknownDevices` |
| K4 | The expiry state leaks to an attacker | The "expired" message is only sent to a caller that proved it holds the device key. | `control.handleWS` |
| K5 | Expired devices still count in isolation decisions | `routes.VisiblePeers` is the boundary and refuses expired devices itself, on both sides. | `TestExpiredDeviceLeavesTheMeshButOwnerStillSeesIt` |

### Control endpoint, Board and Lockers (Phases 1-2, summarised)

| Threat | Mitigation |
|---|---|
| Takeover through first-run setup | One-time setup code printed to the Station log; setup is refused from non-private clients and from anything that came through a proxy (even if trusted-proxy configuration is wrong); failed codes are rate limited globally. |
| Brute force on login or WebDAV | Lockout per (client IP, username) plus a per-username backstop; Argon2id hashes with bounded parameters. **Residual:** the Board is published at the owner's request, so these limits are the only barrier against internet guessing. |
| Spoofed client IP to evade limits | The proxy header is honoured only from `WAYSTATION_TRUSTED_PROXIES`; a throttled warning flags the header from an untrusted peer. |
| Replay or forgery of Rider messages | Ed25519 signatures with timestamp and nonce; station-to-device messages carry a connection nonce and sequence number. |
| Path traversal or cross-user access in Lockers | `os.Root` per user, cleaned paths, no symlinks followed or created, per-user tus staging; WebDAV locks are per user. |
| CSRF / XSS on the Board | Origin and Fetch-Metadata checks, CSRF token, strict CSP, downloads as attachments with `nosniff`. |
| Database or key theft from disk | Keys and backups are mode 0600. The image is `distroless/static:nonroot`, and the compose files never mount the Docker socket or run privileged. The Station also runs with `read_only: true`, all capabilities dropped and `no-new-privileges` (tested with `docker run`), but the compose files do not set those yet. **Residual:** an attacker with the data volume has the Station keys and the database. |

### Guest mode (browser-only preview)

The "Guest mode" button never contacts the Station: the page answers every read from built-in sample data and refuses every change, so it creates no session and has no server-side path to abuse. It shows no real data. Tests: `src/preview.test.ts` (no `fetch`, every change refused) and `e2e/guest-mode.spec.ts` (no request reaches `/api` after the button is pressed).

### Demo mode (`WAYSTATION_DEMO`, REF-4 and REF-8)

"Try the demo" lets anyone who can reach the Board start a guest session without an account. It is off by default.

| Threat | Mitigation | Test |
|---|---|---|
| A guest reaches admin or device features | Every route is closed to guests unless wrapped in `authGuest`/`authRawGuest`; a route marked admin-only refuses guests even if also marked guest-allowed. The guest role is checked on the server, not in the UI. | `TestGuestCannotReachClosedRoutes`, `TestGuestAllowFlagNeverOpensAdminRoutes` |
| A guest signs in with a password, or gets one | Guest accounts store an invalid hash, `Authenticate` refuses them (login and WebDAV share it), and an admin password reset on a guest fails. | `TestGuestCannotSignInWithAPassword`, `TestGuestCannotAuthenticate` |
| Guests fill the disk | 2 MB per file, 10 MB and 100 entries per guest, checked against a fresh disk scan under a lock; no resumable uploads. | `TestGuestLockersAreSmallAndCapped`, `TestGuestFolderCountIsCapped` |
| Guests exhaust the Station or crowd out others | At most 25 live guests (checked in the same SQL statement that creates one), 5 starts per client address per hour, sessions and files deleted after 2 hours. | `TestGuestsAreSeparatedAndCapped`, `TestDemoStartsAreRateLimitedPerClient`, `TestExpiredGuestsAndTheirFilesAreRemoved` |
| One visitor sees another's files | Each guest has its own locker keyed by its user ID. | `TestGuestsAreSeparatedAndCapped` |
| A guest blocks first-run setup or the demo opens before setup | Guests are not counted when checking whether setup is needed, and the demo refuses to start until the admin exists. | `TestDemoNeedsAnAdminFirst` |
| A guest learns about the network | The state response omits the control URL, CA fingerprint and Whistle details for guests. | `TestDemoStartsALimitedGuest` |

**Residual:** a public demo puts a sign-in page on the internet (it needs `WAYSTATION_ALLOW_PUBLIC_CLIENTS`). The per-client limit depends on a correct client address (`WAYSTATION_CLIENT_IP_HEADER` with `WAYSTATION_TRUSTED_PROXIES`); behind a proxy without them, all visitors share one limit. Guest starts are only logged; there is no audit log yet.

### AI providers (Ollama on another machine)

The Station connects to an AI server on the owner's LAN and forwards chats to it. That is a server-side request made on behalf of a user, so it is
treated like any other SSRF risk.

| Threat | Mitigation | Test |
|---|---|---|
| A provider is used to reach the internet, the Station itself or a metadata service | Only private LAN addresses are accepted. An address literal is checked when saved; a name is checked again after resolution, inside the dialer, so DNS rebinding does not help. Loopback, link-local, multicast and public addresses are refused. Redirects are never followed and no environment proxy is used. | `TestParseTarget`, `TestAllowedIP`, `TestDefaultClientRefusesLoopbackAndRedirects`, `TestAdminManagesProviders` |
| The forwarder becomes a general proxy | Only `GET /api/tags` and `POST /api/chat` are sent. The upstream body is rebuilt from the model name and messages, with `stream: true`; options, tools, keep-alive and other fields are dropped. Model names must match a strict pattern. | `TestProbeAndChatAgainstOllama`, `TestParseChatValidation` |
| Someone other than the owner uses the AI or wakes the PC | Every route is admin-only (`b.auth(true, ...)`, which also refuses demo guests), and a provider is looked up by owner, so another user's id is "not found". | `TestOrdinaryUsersCannotUseAI`, `TestGuestCannotReachClosedRoutes`, `TestStoreCreateListDeleteAndIsolation` |
| Abuse of compute, Wake-on-LAN or the connection | Limits per user: 30 chats and 6 wake packets per minute, 4 chats at once, bounded request and reply sizes, a cap of 10 providers. | `TestWakeSendsThePacketAndIsLimited` |

#### API keys for other apps

| Threat | Mitigation | Test |
|---|---|---|
| A stolen database or backup reveals usable keys | Keys are 256-bit random values; only their SHA-256 hash is stored, and the key is shown once. The listing returns a short prefix only. | `TestKeySecretIsRandomAndOnlyItsHashIsStored` |
| A key is used for more than chatting | `/v1/models` and `/v1/chat/completions` only, bound to one provider; every other route returns 401 for a key, and a cookie session returns 401 on `/v1`. | `TestAKeyOpensOnlyTheTwoV1Calls` |
| Guessing keys | Keys are unguessable; wrong keys are also throttled per client address (20 per minute; a right key is never refused for it, so set `WAYSTATION_TRUSTED_PROXIES` behind a proxy to throttle the real client) and are never compared outside a hash lookup. | `TestGuessingKeysIsThrottledPerClient`, `TestKeyLookup` |
| A key outlives its owner or its purpose | The owner must still be an enabled, non-guest admin; keys expire (optional), are revoked at once, and are deleted with their provider. | `TestKeyLookup`, `TestKeyDiesWithItsProvider`, `TestBadMissingRevokedAndExpiredKeysAreRefused` |
| An app turns the Station into a general proxy or a wake-packet cannon | The same fixed upstream calls and request rebuild as the dashboard (images, tools and unknown fields are dropped or refused); 60 requests per minute per key; at most one wake packet per provider every 45 s, and a caller that goes away never triggers one. | `TestParseOpenAIChat`, `TestSleepingPCIsWokenAndTheAppToldToRetry`, `TestKeyRateLimitAndErrorMapping` |

**Residual:** a leaked key lets someone use the owner's compute and wake the PC until it is revoked. Keys have no per-model or per-token budget, and requests are
not logged beyond wake packets and key creation or revocation. `/v1` is reachable wherever the Board is, so over a public domain it faces the internet.

**Residual:** Ollama itself has no sign-in. Anyone on the home LAN can use it directly, and it must not be forwarded on the router. A compromised admin account can
read what the AI says in a chat and can wake the PC; Waystation does not store chats. A stolen admin session over a public domain is the real risk, so a long
password matters (two-factor sign-in is still planned).

## Not defended against

- A compromised Station (it signs the netmap and holds the relay). Mitigations planned: device-signed enrolment, admin approval (DEV-6).
- Traffic-analysis of relayed flows (see R12).
- A malicious enrolled device harassing a third party with small UDP probes (R10).
- Denial of service by an attacker who can saturate the Station's network link or the Cloudflare tunnel.
- Compromise of the machine a user logs in from.

## Fixed after independent code review (commit a780918)

- The bind's batch compaction swapped slice headers, but wireguard-go reads each packet from its own buffer array, so a probe ahead of a real
  packet in one receive batch corrupted it and shared buffers. It now copies bytes into each slot (`TestFilterCompactsABatchByCopyingIntoEachSlot`).
  Windows receives one packet per batch, so only a unit test with separate per-slot buffers exercises this; it has **not** run against a real
  Linux batched receive.
- A WireGuard packet whose receiver index equals the STUN magic cookie was swallowed as STUN; WireGuard message types are now excluded.
- The UDP handshake could adopt a cookie from a delayed reply to an earlier Hello (the hub replaces the session on every Hello). A cookie is now
  trusted only after a ping with it is echoed (`TestUDPHandshakeSurvivesALateReplyToAnEarlierHello`).
- The path manager judged liveness from its own endpoint record rather than WireGuard's, so a path learned by roaming was dropped while idle, and
  any change to a peer's endpoint list discarded a working direct tunnel.
- The migration counted the 180 days from enrolment, which locked out devices older than that on the first start; it now counts from the upgrade.
  Expiry switched off Station-wide ignores stored dates (without losing them), and renew or the admin switch refuse instead of doing nothing.

## Known limitations to fix

- The relay's per-device limit is shared between all of a device's peers; there is no per-pair fairness.
- Mesh name resolution (NET-8) and automatic certificates (TLS-1) are not implemented yet and so are not analysed here.
- The NAT test lab (`deploy/testlab`) and the phone-hotspot acceptance run have not been done; direct-path behaviour has been tested on
  loopback only, with a forwarder standing in for a failing network.
