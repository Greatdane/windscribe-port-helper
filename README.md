# windscribe-ephemeral-port-torrent

Automatically create ephemeral ports in Windscribe and update your torrent client to use the new port

This is a fork of [dumbasPL/windscribe-ephemeral-port-torrent](https://github.com/dumbasPL/windscribe-ephemeral-port-torrent). It adds:

- A regular check that sets the port again if gluetun lost it, for example because the VPN reconnected (`CHECK_INTERVAL`)
- Renewing the port at a time of day you choose, before it expires (`RENEW_AT`)
- Restarting the VPN only for a new port, and always trying to start it again
- An image that does not run as root

> [!CAUTION]
> v3 has not been well tested yet, use at your own risk. Feedback welcome.

# Features

- Automatically (re)create ephemeral port forwards in Windscribe
- Automatically update your torrent client to use the new port
- Support for multiple torrent clients:
  - [Deluge](https://deluge-torrent.org/)
  - [qBittorrent](https://www.qbittorrent.org/)
  - [Transmission](https://transmissionbt.com/)
  - Feel free to request or contribute more
- Automatically update port forwarding in [Gluetun](https://github.com/passteque/gluetun)

# Setup

## Getting authHash

### What? Why?

A while ago [Windscribe added Cloudflare CAPTCHA, and their own CAPTCHA](https://github.com/dumbasPL/windscribe-ephemeral-port-torrent/issues/17)
to the login endpoint, so we can no longer log in using the normal credentials reliably.
Normal web sessions expire, but the session in the Windscribe app doesn't.
Turns out that at some point, they decided to merge the APIs, and now the same token that's used in the app also works with the new web API.
This means that you only need to extract it once, and as long as you don't log out of the desktop app, it will keep working.

### How?

Download the official app and log in

There is a (vibe coded) Python script available [here](./getAuthHash.py) that will extract it for you (Tested on Linux/Windows)

For manual extraction, the value you're looking for is named `authHash` and is located inside of the `wsnetSettings` key in:
 - Linux: `$XDG_CONFIG_HOME/Windscribe/Windscribe2.conf`
 - Windows: `HKCU\Software\Windscribe\Windscribe2`
 - Mac: `~/Library/Preferences/com.windscribe.Windscribe2.plist` (a binary plist)

The token gives access to your Windscribe account, so treat it like a password.

**DON'T LOG OUT! It will invalidate the session.**
If you want to log out without invalidating it, remove the configuration files listed above instead.

## Configuration

Configuration is done using environment variables

At least one torrent client or gluetun is required to be configured.

| Variable | Description | Required | Default |
| :-: | :-: | :-: | :-: |
| WINDSCRIBE_AUTH_HASH | authHash extracted from the desktop app | YES |  |
| DELUGE_URL | The base URL for the deluge web UI | NO |  |
| DELUGE_PASSWORD | The password for the deluge web UI | NO |  |
| DELUGE_HOST_ID | The internal host id to connect to in the deluge web UI. It will be printed in stdout after the first successful connection to deluge | Only if you have more than one connection configured in connection manager | If you have multiple configured in deluge web ui the app will print them out and keep retrying. If you have only one, that one will be used, and you don't need to specify it explicitly |
| QBITTORRENT_URL | The base URL for the qBittorrent web UI | NO |  |
| QBITTORRENT_API_KEY | The API key for the qBittorrent (qBittorrent >= v5.2.0) | NO |  |
| TRANSMISSION_URL | The base URL for the transmission web UI (transmission >= 4.1) | NO |  |
| TRANSMISSION_USERNAME | The username for the transmission web UI | NO |  |
| TRANSMISSION_PASSWORD | The password for the transmission web UI | NO |  |
| GLUETUN_URL | The base URL for the gluetun Control server | NO |  |
| GLUETUN_API_KEY | The API key for the gluetun Control server (needs /v1/portforward permission, and /v1/vpn/status + /v1/publicip/ip when GLUETUN_RESTART is enabled) | NO |  |
| GLUETUN_RESTART | Restart the VPN connection (stop + start) through the gluetun Control server once for every new Windscribe port. Also restarts once if gluetun has no port when this app starts | NO | false |
| CHECK_INTERVAL | How often to check that gluetun and the torrent clients still use the port, and set it again if not (for example after the VPN reconnected). A duration such as `5m` or `1h`, `0` to disable. Does not contact Windscribe | NO | 5m |
| RENEW_AT | Time of day (`HH:MM`, 24 hour) to renew the port at, on the last such time before it expires. This deletes the old port, although it is still valid, and requests a new one. If unset, the port is renewed once it has expired | NO |  |
| TZ | Time zone used for `RENEW_AT` and the logs, for example `Europe/London` | NO | UTC |
| WINDSCRIBE_RETRY_DELAY | how long to wait (in milliseconds) before retrying after a windscribe error. | NO | 3600000 (1 hour) |
| WINDSCRIBE_EXTRA_DELAY | how long to wait (in milliseconds) after the ephemeral port expires before trying to create a new one. | NO | 60000 (1 minute) |
| TORRENT_RETRY_DELAY | how long to wait (in milliseconds) before retrying after a torrent client error. Unreachable clients don't prevent the other clients from being updated. | NO | 300000 (5 minutes) |

## Running

### Using docker (and docker compose in this example)

```yaml
services:
  windscribe-ephemeral-port-torrent:
    image: ghcr.io/greatdane/windscribe-ephemeral-port-torrent:latest
    restart: unless-stopped
    environment:
      WINDSCRIBE_AUTH_HASH: <authHash>
      # DELUGE_URL: http://deluge:8112
      # DELUGE_PASSWORD: <password>
      # QBITTORRENT_URL: http://qbittorrent:8080
      # QBITTORRENT_API_KEY: <apiKey>
      # TRANSMISSION_URL: http://transmission:9091
      # TRANSMISSION_USERNAME: <username>
      # TRANSMISSION_PASSWORD: <password>
      # GLUETUN_URL: http://gluetun:8000
      # GLUETUN_API_KEY: <apiKey>
      # GLUETUN_RESTART: true
      # CHECK_INTERVAL: 5m
      # RENEW_AT: "04:30"
      # TZ: Europe/London
```

### Replacing the port right away

Start the app with `-renew` to replace the current port at startup. Remove the flag again afterwards, or every start requests a new port.

An existing port with different external and internal numbers is always replaced, because torrent clients need them to match.

### Native

make a `.env` file with the necessary configuration

```bash
go build -o windscribe-ephemeral-port-torrent
./windscribe-ephemeral-port-torrent
```

Make yourself a systemd service or something

# AI disclaimer

[Previous versions](https://github.com/dumbasPL/windscribe-ephemeral-port-torrent/tree/v2)
of this project were fully handwritten by dumbasPL, this is an AI-assisted rewrite of the original 
codebase in GO with support for more torrent clients.

The changes in this fork were also written with AI assistance.

# License

[MIT](./LICENSE)

# Contributing

With pet projects, I prefer to write things myself.
No guarantees that I won't abandon your PR for 2 years and then re-write it.
Debugging, testing, and feedback always welcome.