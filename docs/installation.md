# Installing Waystation

This guide takes you from nothing to a running Waystation with your first device connected. It is written for a home server or NAS, but any machine that runs Docker will do.

**What you will end up with:** one container (the **Station**) that serves the dashboard (the **Departures Board**), stores your files (**Lockers**), and coordinates a private WireGuard network between your devices.

- [1. What you need](#1-what-you-need)
- [2. Install the Station](#2-install-the-station)
  - [Option A: Docker Compose](#option-a-docker-compose-any-linux-machine-or-nas)
  - [Option B: Synology Container Manager](#option-b-synology-container-manager)
- [3. First sign-in](#3-first-sign-in)
- [4. Add your first device](#4-add-your-first-device)
- [5. Optional features](#5-optional-features)
- [6. Updating, backing up and removing](#6-updating-backing-up-and-removing)
- [7. Troubleshooting](#7-troubleshooting)
- [8. What has and has not been tested](#8-what-has-and-has-not-been-tested)

---

## 1. What you need

| You need | Why |
|---|---|
| A machine that stays on, with **Docker** and **Docker Compose** (a NAS, mini PC, Raspberry Pi 4/5 or a small server) | Runs the Station. The image supports `linux/amd64` and `linux/arm64`. |
| About 100 MB of disk plus room for your files | The image is about 31 MB. Lockers store files under `./data`. |
| Shell access to that machine (SSH is fine) | To create the data folder and read the setup code. |
| A Linux computer for each device you want on the mesh | The device agent (`way`) is Linux-only today and needs root to create the tunnel. Windows, macOS and phone clients are not available yet. |
| *(Optional)* Go 1.27.4 or newer on the device | Only to build `way` (see [section 4](#4-add-your-first-device)). Prebuilt `way` binaries are not published yet. |

You do **not** need an account anywhere, a domain name, or an open router port to try it on your home network.

---

## 2. Install the Station

The image is published at `ghcr.io/nookarin/waystation`. Use a **version tag** (for example `1.1.0`) rather than `latest` so you decide when to update and can roll back. Find the current tag on the [packages page](https://github.com/nookarin?tab=packages).

### Option A: Docker Compose (any Linux machine or NAS)

1. **Make a folder** and download the compose file:

   ```sh
   mkdir waystation && cd waystation
   curl -O https://raw.githubusercontent.com/nookarin/waystation/main/deploy/compose.yaml
   ```

2. **Create the data folder and give it to the container's user.** The container runs as an unprivileged user (`65532`), not as root, so it can only write to a folder it owns:

   ```sh
   mkdir data
   sudo chown -R 65532:65532 data
   ```

3. **Edit `compose.yaml`.** Open it in a text editor and change these lines:

   ```yaml
   image: ghcr.io/nookarin/waystation:1.1.0      # pin a version
   ...
   environment:
     WAYSTATION_PUBLIC_URL: "http://192.168.1.20:8081"   # an address your devices can reach (see below)
   ```

   `WAYSTATION_PUBLIC_URL` is the address your devices use to reach the Station's **control endpoint** (port 8081). It is written into every device ticket. On a home network use the server's LAN address, for example `http://nas.lan:8081` or `http://192.168.1.20:8081`. Do not leave it empty if you plan to add devices.

   If another program already uses port 8080 (Synology DSM often does), add these two lines under `environment:` as well:

   ```yaml
   WAYSTATION_BOARD_ADDR: ":18080"
   WAYSTATION_CONTROL_ADDR: ":18081"
   ```

   and use `18081` in `WAYSTATION_PUBLIC_URL`.

4. **Start it:**

   ```sh
   docker compose up -d
   docker compose logs waystation
   ```

   On Synology and some other systems, Docker needs `sudo` (`sudo docker compose up -d`).

   The log shows the one-time **setup code**. You will need it in the next step:

   ```sh
   docker compose logs waystation | grep setup_code
   ```

### Option B: Synology Container Manager

1. Install **Container Manager** from Package Center (DSM 7.2 or newer).
2. In **File Station**, create the folder `/docker/waystation` and, inside it, a folder called `data`.
3. Put `compose.yaml` into `/docker/waystation` (download it from `deploy/compose.yaml` in the repository and upload it with File Station).
4. Edit the file as in Option A, step 3: pin the image tag and set `WAYSTATION_PUBLIC_URL`. DSM uses ports 80, 443, 5000 and 5001, and often 8080, so set the 18080/18081 ports shown above.
5. Give the container's user the data folder. Turn on SSH (Control Panel, Terminal & SNMP), connect, and run:

   ```sh
   cd /volume1/docker/waystation
   sudo chown -R 65532:65532 data
   ```

   Turn SSH off again afterwards if you do not need it.
6. In Container Manager open **Project**, then **Create**. Name it `waystation`, set the path to `/docker/waystation`, choose **Use existing docker-compose.yml**, and continue until the project is built and running.
7. Open the project's **Log** tab and find the `setup_code` line.

> If you see `permission denied` for `/data/waystation.db`, step 5 was missed. If you see `address already in use`, change the ports as in Option A.

---

## 3. First sign-in

1. Open the dashboard in your browser: `http://<server-address>:8080` (or `:18080` if you changed the port).

   **First-run setup works only from your local network.** This is deliberate: nobody on the internet can claim a fresh install.
2. Enter the **setup code** from the log, choose an **admin username** and a **password** (at least 12 characters; a passphrase works well), and create the account.
3. Sign in. You land on the **Devices** page.

You can also click **Guest mode** on the sign-in page at any time to look at a sample dashboard without an account. It shows fake data and changes nothing.

### Who can register?

In **Settings**, choose the registration mode:

| Mode | Meaning |
|---|---|
| **Invite only** (default) | New accounts need an invite code that an admin creates on the **Users** page. |
| **Closed** | Nobody can register. |
| **Open** | Anyone who can reach the page can register. Use it only on a network you trust. |

---

## 4. Add your first device

A **ticket** is a single-use code that enrolls one device. It expires after 10 minutes.

### 4.1 Get the `way` program

Prebuilt downloads are not published yet, so build it once from source on the device (it is a single static file with no other dependencies). You need [Go 1.27.4 or newer](https://go.dev/dl/) and git:

```sh
git clone https://github.com/nookarin/waystation.git
cd waystation
CGO_ENABLED=0 go build -trimpath -o way ./cmd/way
sudo install way /usr/local/bin/way
way version
```

(Building the Station itself from source needs Node.js as well; see the README. You only need Go for `way`.)

### 4.2 Enroll and connect

1. In the dashboard, open **Devices** and click **New ticket**. A code and a command appear. A QR code appears too, for the phone app.
2. On the device, run the command it shows:

   ```sh
   way join wst1.…            # paste the whole ticket
   sudo way up                # connect (creating the tunnel needs root)
   way status                 # shows this device and its peers
   ```

   `way join` takes an optional `--name` (default: the hostname). The device must be able to reach the address in `WAYSTATION_PUBLIC_URL`.
3. The device now shows as **online** in the dashboard.

Every device can reach the Station at `10.77.0.1`. Your own devices can reach each other, and devices that belong to **different users** cannot reach each other.

Other commands: `way leave` forgets this enrollment, `way whistle <device>` wakes one of your devices, and `way lockers mount ~/lockers --user NAME` mounts your files (needs [rclone](https://rclone.org/install/)).

**Test network** (on each device) sends 10 small probes over the mesh and shows the delay range, jitter, packet loss and a streaming rating: *good* (no loss, delay up to 30 ms, jitter up to 8 ms), *fair* (loss up to 2%, delay up to 60 ms, jitter up to 20 ms) or *poor*. It does not measure bandwidth. A connection through the Signal Box relay adds delay, so a direct connection rates better.

Device keys expire after a set time. The dashboard warns you before that and offers a **Renew** button.

---

## 5. Optional features

### Lockers (your files)

Open **Lockers** in the dashboard to browse, upload (resumable, any size), download, move and delete files. The same files are available over WebDAV and with `way lockers mount`. Files live in `./data/lockers`.

### Wake-on-LAN (Whistle)

Waking a sleeping machine needs the Station to share your LAN, which is why the compose file uses `network_mode: host`. Keep it. On each machine you want to wake, turn on Wake-on-LAN in its BIOS and network adapter, and save its **MAC address** on the device page (**Edit**). Then press **Wake**, or run `way whistle <device>`. If the Station cannot reach your LAN, the dashboard shows a warning with the reason.

### Local AI from anywhere (Ollama)

1. On your PC, install [Ollama](https://ollama.com), run `ollama pull llama3.2`, and make it listen on your network: set the environment variable `OLLAMA_HOST=0.0.0.0` and restart Ollama. In your firewall allow port 11434 **from your home network only**.
2. In the dashboard open **AI** and add a server: a name, its LAN address (for example `http://192.168.1.50:11434`) and its MAC address.
3. Chat. If the PC is asleep, the Station sends a Wake-on-LAN packet, waits for Ollama to come up (up to 3 minutes), then streams the answer.
4. To let other apps use your models, create an **API key** on the same page. Point the app at `http://<station>/v1` with the key as its bearer token. Keys are shown once and can be revoked. If the PC is asleep, the app receives `503` with a `Retry-After` header while it wakes, so it should retry.

The Station connects only to private home-network addresses, and only admins can use these features.

### Colors and wallpaper

The round button in the bottom-right corner of every page (also the sign-in page) opens **Appearance**: light, dark or system mode, an accent color, and a wallpaper. Pick one of the 15 built-in wallpapers or use **Add your own image** (up to 12; they are shrunk and kept in this browser only, never sent to the Station). **Fade** and **Blur** keep text readable. These settings belong to the browser, not the account, so each device sets its own. **Reset** restores the defaults.

### HTTPS on your local network

The Station also serves the dashboard over HTTPS on port 8443 with its own certificate authority. Download the CA certificate from **Settings**, check that its fingerprint matches, and trust it on each device. Instructions are on that page.

### Reaching it from outside your home

Waystation can be published on a domain (for example behind a Cloudflare Tunnel) so devices can join from anywhere. This opens the **sign-in page** to the internet, so read the security notes first. The full, tested set of settings is in the README section [Publishing behind a reverse proxy or Cloudflare Tunnel](../README.md#publishing-behind-a-reverse-proxy-or-cloudflare-tunnel), and the files `deploy/compose.public.yaml` and `deploy/cloudflared.example.yml`.

The short version:

- Use its own subdomain such as `https://waystation.nookarin.dev`, with TLS ending at the proxy.
- Set `WAYSTATION_PUBLIC_URL`, `WAYSTATION_SECURE_COOKIES=true`, `WAYSTATION_ALLOW_PUBLIC_CLIENTS=true`, `WAYSTATION_CLIENT_IP_HEADER` and **`WAYSTATION_TRUSTED_PROXIES`** (your proxy's address). Without the last one, every visitor shares one rate-limit bucket.
- Route `/control/` to port 8081 and everything else to port 8080 (or your changed ports).
- Create the admin account on your LAN first. Setup is refused through the proxy.
- A Cloudflare Tunnel carries web traffic only, so remote devices connect through the built-in WebSocket relay instead of direct WireGuard.
- To let strangers look around safely, leave **Guest mode** (always available, no server access). Only turn on `WAYSTATION_DEMO=true` if you want visitors to get real, limited guest sessions.

### Settings reference

| Setting | Default | What it does |
|---|---|---|
| `WAYSTATION_PUBLIC_URL` | empty | Address devices use to reach the control endpoint. Written into tickets. |
| `WAYSTATION_BOARD_ADDR` | `:8080` | Dashboard on your LAN (`off` = mesh only). |
| `WAYSTATION_CONTROL_ADDR` | `:8081` | Control endpoint for enrollment and device traffic. |
| `WAYSTATION_TLS_ADDR` | `:8443` | Dashboard over HTTPS (`off` disables it). |
| `WAYSTATION_TLS_HOSTS` | empty | Extra names or IPs for the HTTPS certificate. |
| `WAYSTATION_DATA` | `/data` | Where everything is stored. |
| `WAYSTATION_MAX_UPLOAD_MB` | `0` | Limit for one upload (`0` = unlimited). |
| `WAYSTATION_DEMO` | off | Adds **Try the demo** to the sign-in page. |

The full list, including relay and WireGuard ports, is in the README.

---

## 6. Updating, backing up and removing

### Update

1. Look up the newest version tag.
2. Change the `image:` line in `compose.yaml` (for example to `1.1.1`).
3. Run `docker compose pull && docker compose up -d`. In Container Manager: stop the project and **Build** again. The container must be recreated; a plain restart keeps the old image.
4. Refresh the dashboard with Ctrl+Shift+R, open **Settings** and check that **About → Station version** shows the version you chose. If the About card is missing, you are still running an older image.

Your data stays in `./data`. The database is upgraded automatically on start and **cannot be downgraded**, so back up before updating.

To update by itself every night, add `deploy/compose.autoupdate.yaml` (it needs the Docker socket, so read the notes at the top of that file first).

### Back up

Everything that matters is in the `data` folder: the database, keys, and your files.

```sh
docker compose stop
tar czf waystation-backup-$(date +%F).tar.gz data
docker compose start
```

Keep a copy somewhere other than the server. To restore, stop the container, put the folder back, and make sure it is owned by `65532`.

### Remove

```sh
docker compose down
```

This keeps your data. To delete everything, also remove the `data` folder. On each device run `way leave`.

---

## 7. Troubleshooting

| What you see | Cause and fix |
|---|---|
| `open database: ... /data/waystation.db: permission denied` | The data folder is not owned by the container's user. Run `sudo chown -R 65532:65532 data`, then restart. |
| `board listener: listen tcp :8080: bind: address already in use` | Something else uses the port. Set `WAYSTATION_BOARD_ADDR: ":18080"` and `WAYSTATION_CONTROL_ADDR: ":18081"`. |
| `permission denied ... /var/run/docker.sock` | Your user cannot use Docker. Prefix the command with `sudo`. |
| `no such file` for a compose file | You are in the wrong folder, or a `-f` file was not copied. Check with `ls`. |
| Image pull says `unauthorized` or `denied` | The image package is private. Make it public on GitHub, or log in with `docker login ghcr.io`. |
| Image pull says `manifest unknown` | The tag does not exist. Check the spelling and the packages page. |
| The setup page says setup is only available from the local network | You are going through a proxy or from outside. Open the LAN address directly. |
| You cannot find the setup code | `docker compose logs waystation \| grep setup_code`. It is printed when the Station starts while no admin account exists yet. |
| `way join` cannot reach the Station | Check `WAYSTATION_PUBLIC_URL` is an address the device can reach, and that port 8081 (or yours) is open on the server's firewall. |
| `way up` fails | It needs root (`sudo way up`) and a Linux kernel with WireGuard and `/dev/net/tun`. |
| The ticket is rejected | Tickets work once and expire after 10 minutes. Make a new one. |
| Wake-on-LAN does nothing | The container must use host networking, the target needs Wake-on-LAN enabled, and the MAC address must be right. The Settings page shows whether Whistle is available. |
| The dashboard has no round Appearance button, or **Settings** has no **About** card | The page is served by an older image or an old cached copy. Recreate the container from the new image (`docker compose pull && docker compose up -d`), then press Ctrl+Shift+R. |
| The dashboard says `client IP header present from untrusted peer` (log) | `WAYSTATION_TRUSTED_PROXIES` does not match your proxy. Put the address from the log, as `/32`, in that setting. |

To see what is happening, read the logs: `docker compose logs -f waystation`. Set `WAYSTATION_LOG_LEVEL: "debug"` for more detail.

---

## 8. What has and has not been tested

Honest status, so you know what to expect:

- **Tested automatically:** accounts, tickets, the signed control channel, the mesh logic, Lockers, the dashboard, the AI features and key handling, and the guest protections. See the [threat model](threat-model.md) for what each protection is tested by.
- **Run for real by the author:** the published image on a Synology NAS behind a Cloudflare Tunnel.
- **Not yet verified on real hardware:** waking a genuinely sleeping PC, the local AI path against a real Ollama, Lockers on a Synology volume, and NAT traversal on real networks.
- **Not available yet:** Windows and macOS device agents, a working phone app, mesh name resolution, and automatic certificates for your own domain.

Found a problem? Please open an issue at <https://github.com/nookarin/waystation/issues> and include the relevant lines from `docker compose logs waystation`. Remove any setup code, tickets or keys first.
