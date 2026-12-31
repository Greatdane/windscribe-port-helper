<img src="./logo.png" alt="" width="96">

# windscribe-port-helper

Keeps your Windscribe forwarded port working, without you having to touch it.

Torrent clients need an open port so that others can connect to you. Windscribe's free (ephemeral) ports expire after 7 days, and [Gluetun](https://github.com/passteque/gluetun) cannot renew them. Without a helper you have to request a new port every week and enter it in both Gluetun and your torrent client.

This small container does it for you:

- Requests a new port from Windscribe before the old one expires, at a time of day you choose
- Sets it in Gluetun and in qBittorrent, Deluge or Transmission
- Checks every few minutes that the port is still set, and sets it again if the VPN reconnected and Gluetun lost it

It needs a Windscribe Pro plan. It is not made by or connected to Windscribe, and uses the same web API as their app, which could change.

## Why this fork exists

This is a fork of [dumbasPL/windscribe-ephemeral-port-torrent](https://github.com/dumbasPL/windscribe-ephemeral-port-torrent), which did the hard part of working out the Windscribe API. The original only looks at the port again once it expires. If the VPN reconnects in the meantime, Gluetun forgets the port and it stays closed for up to a week.

What is different here:

| | Original | This fork |
| --- | --- | --- |
| Port lost after a VPN reconnect | Stays closed until the next renewal | Set again within `CHECK_INTERVAL` |
| Renewal | One minute after the port expired | Optionally at a set time before that (`RENEW_AT`) |
| VPN restarts | Whenever Gluetun's port differs | Only for a new port |
| Restart that fails halfway | Could leave the VPN stopped | Always tries to start it again |
| Rejected token | Generic API error | The log says what to do |
| Container | Runs as root | Runs as an unprivileged user |

It also has tests, updated dependencies, and does not follow redirects with your keys.

## Setup

### 1. Get your Windscribe token

Logging in with a password needs a CAPTCHA, so this uses the token (`authHash`) that the Windscribe desktop app stores. It also works if your account uses two-factor authentication.

1. Install the [Windscribe desktop app](https://windscribe.com/download) and sign in.
2. Run [`getAuthHash.py`](./getAuthHash.py) on the same computer: `python3 getAuthHash.py`

**Do not log out of the app afterwards**, as that cancels the token. Quitting the app is fine. The token gives access to your Windscribe account, so treat it like a password.

<details>
<summary>Finding the token by hand</summary>

Look for `authHash` inside the `wsnetSettings` value in:

- macOS: `~/Library/Preferences/com.windscribe.Windscribe2.plist`
- Linux: `~/.config/Windscribe/Windscribe2.conf`
- Windows: `HKCU\Software\Windscribe\Windscribe2` in the registry

</details>

### 2. Give it access to Gluetun

Make up a long random key, for example with `openssl rand -hex 32`, and save this as `auth/config.toml` in the folder that is mounted as `/gluetun` in the Gluetun container:

```toml
[[roles]]
name = "port-helper"
routes = ["GET /v1/portforward", "PUT /v1/portforward", "PUT /v1/vpn/status", "GET /v1/publicip/ip"]
auth = "apikey"
apikey = "your-random-key"
```

Remove `FIREWALL_VPN_INPUT_PORTS` from Gluetun if you set it for the old port, then restart Gluetun.

### 3. Get a qBittorrent API key

In qBittorrent 5.2 or later, create an API key in the Web UI settings. For Deluge or Transmission see [all settings](#all-settings).

### 4. Run the container

The examples share Gluetun's network. The helper can then reach both apps on `127.0.0.1`, and no extra ports have to be opened.

#### Docker Compose

```yaml
services:
  gluetun:
    image: qmcgaw/gluetun
    cap_add:
      - NET_ADMIN
    devices:
      - /dev/net/tun
    volumes:
      - ./gluetun:/gluetun # contains auth/config.toml
    ports:
      - 8080:8080 # qBittorrent web UI
    environment:
      VPN_SERVICE_PROVIDER: windscribe
      VPN_TYPE: openvpn
      OPENVPN_USER: <user>
      OPENVPN_PASSWORD: <password>
    restart: unless-stopped

  qbittorrent:
    image: lscr.io/linuxserver/qbittorrent
    network_mode: service:gluetun
    volumes:
      - ./qbittorrent:/config
      - ./downloads:/downloads
    restart: unless-stopped

  windscribe-port-helper:
    image: ghcr.io/greatdane/windscribe-port-helper
    network_mode: service:gluetun
    environment:
      WINDSCRIBE_AUTH_HASH: <token from step 1>
      GLUETUN_URL: http://127.0.0.1:8000
      GLUETUN_API_KEY: <key from step 2>
      GLUETUN_RESTART: "true"
      QBITTORRENT_URL: http://127.0.0.1:8080
      QBITTORRENT_API_KEY: <key from step 3>
      RENEW_AT: "04:30"
      TZ: Europe/London
    read_only: true
    cap_drop:
      - ALL
    restart: unless-stopped
```

#### Unraid

In the **Docker** tab choose **Add Container** and fill in:

- **Name:** `windscribe-port-helper`
- **Repository:** `ghcr.io/greatdane/windscribe-port-helper`
- **Network Type:** the option to use another container's network, then your Gluetun container

Then use **Add another Path, Port, Variable, Label or Device** to add each entry under `environment` above as a **Variable**. Unraid sets `TZ` itself. For the logo, turn on **Advanced View** and set **Icon URL** to `https://raw.githubusercontent.com/Greatdane/windscribe-port-helper/master/logo.png`. In the list of containers, place the helper below Gluetun so that it starts later.

#### Docker

```bash
docker run -d --name windscribe-port-helper --restart unless-stopped \
  --network container:gluetun --read-only --cap-drop ALL \
  -e WINDSCRIBE_AUTH_HASH=<token> \
  -e GLUETUN_URL=http://127.0.0.1:8000 -e GLUETUN_API_KEY=<key> -e GLUETUN_RESTART=true \
  -e QBITTORRENT_URL=http://127.0.0.1:8080 -e QBITTORRENT_API_KEY=<key> \
  -e RENEW_AT=04:30 -e TZ=Europe/London \
  ghcr.io/greatdane/windscribe-port-helper
```

## Reading the log

When all is well there is one line per renewal, and the regular checks log nothing:

```
OK: port 12345 is set everywhere, next renewal Thu 7 Jan 04:30 GMT
```

| Message | Meaning |
| --- | --- |
| `Set port 12345 in gluetun (was not set)` | The VPN reconnected and the port was set again. Nothing to do |
| `ERROR: Windscribe rejected the token` | You were logged out. Sign in to the Windscribe app, replace `WINDSCRIBE_AUTH_HASH` and restart the container |
| `ERROR: could not update the Windscribe port` | Windscribe could not be reached or refused. It is tried again automatically, and the next line says how long the current port still works |
| `ERROR: could not read the port from ...` or `could not set port ...` | Gluetun or the torrent client is not running, or its address or key is wrong |

## All settings

Set at least one of Gluetun, qBittorrent, Deluge or Transmission.

| Variable | Description | Default |
| --- | --- | --- |
| `WINDSCRIBE_AUTH_HASH` | Token from the Windscribe desktop app. **Required** | |
| `RENEW_AT` | Time of day (`HH:MM`, 24 hour) to renew the port, on the last such time before it expires. If not set, it is renewed one minute after it expired | |
| `CHECK_INTERVAL` | How often to check that the port is still set, such as `5m` or `1h`, or `0` to turn it off. Does not contact Windscribe | `5m` |
| `TZ` | Time zone for `RENEW_AT` and the log | `UTC` |
| `GLUETUN_URL` | Address of Gluetun's control server | |
| `GLUETUN_API_KEY` | Key from Gluetun's `auth/config.toml` | |
| `GLUETUN_RESTART` | Reconnect the VPN for every new port. Also reconnects if Gluetun has no port when the helper starts | `false` |
| `QBITTORRENT_URL` | Address of the qBittorrent web UI | |
| `QBITTORRENT_API_KEY` | qBittorrent API key (5.2 or later) | |
| `DELUGE_URL` | Address of the Deluge web UI | |
| `DELUGE_PASSWORD` | Password for the Deluge web UI | |
| `DELUGE_HOST_ID` | Only needed if Deluge has several hosts. The log lists them | |
| `TRANSMISSION_URL` | Address of the Transmission web UI (4.1 or later) | |
| `TRANSMISSION_USERNAME` | Transmission username. Required for Transmission | |
| `TRANSMISSION_PASSWORD` | Transmission password. Required for Transmission | |
| `WINDSCRIBE_RETRY_DELAY` | Milliseconds to wait after a failed Windscribe request | `3600000` (1 hour) |
| `WINDSCRIBE_EXTRA_DELAY` | Milliseconds to wait after the port expired, without `RENEW_AT` | `60000` (1 minute) |
| `TORRENT_RETRY_DELAY` | Milliseconds to wait after Gluetun or a torrent client failed | `300000` (5 minutes) |

Good to know:

- Renewing deletes the old port and requests a new one, so the number changes. With `GLUETUN_RESTART` the VPN drops for a few seconds.
- An existing Windscribe port with different external and internal numbers is replaced, because torrent clients need them to match.
- To replace the port right away, start the container once with the argument `-renew`.

## Building it yourself

```bash
docker build -t windscribe-port-helper .
```

Or with Go: `go build -o windscribe-port-helper .` It also reads settings from a `.env` file in the current folder.

## Credits and license

Based on the work of [dumbasPL (nezu)](https://github.com/dumbasPL/windscribe-ephemeral-port-torrent). Both the original Go version and the changes in this fork were written with AI assistance.

[MIT](./LICENSE)
