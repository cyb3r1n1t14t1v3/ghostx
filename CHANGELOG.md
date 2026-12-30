# Changelog

All notable changes to this project are documented in this file.
The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- Configurable web UI listen address: `ghx serve --addr`, `GHOSTX_WEB_ADDR`
  env, `web.addr` config key (default 127.0.0.1; needed to reach the UI from
  outside a container); daemon.json now records the address.
- TUI overhaul: btop-style dashboard (state banner, up/down sparklines scaled
  to the terminal, session/month totals, hint bar), `?`/`F1` help overlay with
  all keybindings (EN/RU), vim-style navigation, inline "add subscription by
  URL" input, connection detail popup, start/stop with confirmations, server
  quick-switch (stop+restart), graph window cycling (5m/1h/24h, persisted),
  and a working Web UI toggle in settings (`w`).
- `ghx connect` now delegates to a running `ghx serve` daemon: the session is
  started through the daemon API, so the web UI, TUI and `ghx status` observe
  the same session; Ctrl+C stops it via the daemon. `--standalone` forces the
  old foreground behavior; `tun-direct` stays foreground (the daemon has no
  such mode yet).

### Fixed

- Daemon API client uses a 3-minute timeout for session start (health checks
  can exceed the old 10s client timeout).

## [0.2.0] - 2026-12-30

### Added

- Clash/mihomo-compatible API shim (`internal/clashapi`) + embedded MetaCubeXD
  dashboard: the daemon now serves the official MetaCubeXD UI at `/`, the
  classic ghostx SPA at `/classic/`, and a mihomo-style REST/WS API
  (`/version`, `/configs`, `/proxies`, `/connections`, `/traffic`, `/logs`,
  `/rules`) guarded by the daemon token (Bearer header, `?token=` or
  `?secret=`). Point MetaCubeXD's API address at the daemon host with the
  daemon.json token as secret.

## [0.1.0] - 2026-12-30

First release of ghostx — a fork of happ-cli, rebuilt around a headless daemon
with interactive and web front-ends.

### Added

- Renamed the project to **ghostx** (module `github.com/cyb3r1n1t14t1v3/ghostx`,
  binary `ghx`, config dir `~/.config/ghostx`).
- Headless daemon (`ghx serve`) with a localhost-only HTTP/WebSocket API
  (bearer-token auth): status, start/stop, profiles, servers, connections,
  traffic, rules, apps, totals, logs.
- Web UI dashboard (Metacubexd-style, embedded static assets) served by the
  daemon on `127.0.0.1:8080` by default; token generated and persisted on
  first run.
- Interactive bubbletea TUI (`ghx`): profile picker, live traffic graphs
  (5m / 1h / 24h windows), connection list with process attribution, routing
  rules editor, settings (EN/RU language, light/dark theme, vim keys).
- Per-profile routing rules: `all` / `only` / `exclude` by process name or UID,
  enforced with iptables mark chains (`GHOSTX_APPS`, `GHOSTX_KS`) and optional
  kill switch.
- SOCKS accounting proxy in front of xray: per-connection byte accounting and
  peer-process attribution from the daemon's own connections.
- Traffic history store with session totals, per-profile totals and monthly
  totals (`ghx status`).
- systemd service integration: `ghx service install|uninstall|status|logs`.
- Subscription auto-update for active sessions (`auto-update` config).
- CLI commands: `ghx add`, `ghx start`, `ghx stop`, `ghx status`, `ghx apps`,
  `ghx rules show|set`.
- Rotated file logging (`~/.local/state/ghostx/ghostx.log`) plus `ghx service logs`.
- Release tooling: goreleaser config and CI workflow producing `ghx`/`ghostx`
  binaries for linux/darwin/windows across amd64/arm64/armv5-7/mips.

### Changed

- Connectivity health checks (`ghx connect` pre-checks) tolerate slow tunnels:
  per-attempt cap raised 3s → 10s, daemon readiness gate 15s → 30s.
- xray DNS config accepts multiple DoH resolvers.

### Fixed

- SOCKS accounting proxy now performs a proper SOCKS5 greeting with the
  upstream xray and no longer duplicates the address-type byte, which made
  xray reject proxied connections.
- `ghx add` no longer depends on removed helpers; single share links are stored
  in a `manual` profile.

[Unreleased]: https://github.com/cyb3r1n1t14t1v3/ghostx/compare/v0.2.0...HEAD
[0.2.0]: https://github.com/cyb3r1n1t14t1v3/ghostx/releases/tag/v0.2.0
[0.1.0]: https://github.com/cyb3r1n1t14t1v3/ghostx/releases/tag/v0.1.0