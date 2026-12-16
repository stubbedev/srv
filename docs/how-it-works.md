# How it works

- **Traefik** (pinned to `v3.7`) terminates TLS on :80 and :443 and
  routes by `Host` rule from generated file-provider configs in
  `~/.config/srv/traefik/conf/`. Its dashboard is at
  `http://127.0.0.1:15390/dashboard/`.
- **Local TLS** (`--local`): certificates from srv's vendored
  [mkcert](https://github.com/FiloSottile/mkcert) CA, trusted by the
  system and browsers.
- **Production TLS**: Let's Encrypt through Traefik's ACME resolver,
  renewed automatically.
- **DNS**: the daemon's embedded server answers every registered local
  domain with `127.0.0.1` (any TLD) on `127.0.0.1:15353`. Other names
  under a routed domain are forwarded to `upstream_dns` or, by default,
  the network's own resolvers (systemd-resolved's uplink servers, followed
  across network changes; Google DNS where there are none). A forward
  answers or fails within 2 seconds, never leaving the client waiting.
  `srv install` routes the local domains to it: on systemd-resolved 258+
  through a DNS delegate (`/etc/systemd/dns-delegate.d/srv.dns-delegate`,
  `DefaultRoute=no`), so no other lookup on the host passes through srv;
  on older resolved through a global server in
  `/etc/systemd/resolved.conf.d/srv-local.conf`. `srv doctor` reports
  routing that does not match, including the files to generate when they
  are managed elsewhere (NixOS). Zone files stay in hand-editable dnsmasq
  format, watched and re-read on `SIGHUP`.
- **The daemon** watches site metadata and Docker events and hosts the
  DNS and static servers; see [Daemon](daemon.md).
- **State** is plain YAML under `~/.config/srv/`; see
  [Configuration](configuration.md#all-paths).
