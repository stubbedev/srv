// Package daemon — dns_zones.go feeds the embedded DNS server from the
// structured config instead of waiting on the rendered dnsmasq files: a
// dnsd.ZoneSnapshot is built from the local-domains registry, the DNS-alias
// redirect files, and config.yml's upstream list, and pushed into the
// running server in-process. The generated files remain loaded inside dnsd
// as the fallback layer — daemon start before the first snapshot lands, and
// hand-written entries during debugging.
package daemon

import (
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/stubbedev/fsd"

	"github.com/stubbedev/srv/internal/constants"
	"github.com/stubbedev/srv/internal/dnsd"
	"github.com/stubbedev/srv/internal/traefik"
)

// dnsZoneDebounce coalesces the event burst a registry save produces into
// one snapshot build.
const dnsZoneDebounce = 200 * time.Millisecond

// startDNSZoneSource watches the structured DNS inputs — the local-domains
// registry in the traefik dir, the redirect-*.yml alias files in its conf
// dir, and config.yml — and rebuilds the server's zone snapshot on every
// change, until the daemon stops. Best-effort: a watcher failure is logged
// and DNS keeps serving the last snapshot over the file fallback, converging
// on the next registry change or daemon restart.
func (d *Daemon) startDNSZoneSource() {
	var dirs []string
	seen := map[string]bool{}
	for _, dir := range []string{d.cfg.TraefikDir, d.cfg.TraefikConfDir(), d.cfg.Root} {
		if dir == "" || seen[dir] {
			continue
		}
		seen[dir] = true
		dirs = append(dirs, fsd.Literal(dir))
	}
	w, err := fsd.New(
		fsd.WithPaths(dirs...),
		fsd.WithFilter(func(ev fsd.Event) bool { return isDNSInput(ev.Path) }),
	)
	if err != nil {
		d.log("DNS zone source unavailable (file changes apply on restart): %v", err)
		return
	}
	d.background.Go(func() {
		defer func() { _ = w.Close() }()
		d.dnsZoneLoop(w.Events(), w.Errors())
	})
}

// isDNSInput reports whether a changed file is one of the structured DNS
// inputs. Everything else in the watched directories (Traefik dynamic
// config, site routes, logs) re-renders without touching the registry, so
// the snapshot must not rebuild for it.
func isDNSInput(path string) bool {
	base := filepath.Base(path)
	switch {
	case base == constants.LocalDomainsFile, base == constants.UserConfigFile:
		return true
	case strings.HasPrefix(base, constants.RedirectConfigPrefix) && strings.HasSuffix(base, constants.ExtYAML):
		return true
	default:
		return false
	}
}

// dnsZoneLoop drains watcher events and rebuilds the zone snapshot,
// debounced, until the daemon context is done.
func (d *Daemon) dnsZoneLoop(events <-chan fsd.Event, errs <-chan error) {
	debounce := time.NewTimer(dnsZoneDebounce)
	if !debounce.Stop() {
		<-debounce.C
	}
	pending := false
	markPending := func() {
		if !pending {
			pending = true
			debounce.Reset(dnsZoneDebounce)
		}
	}
	for {
		select {
		case <-d.ctx.Done():
			return
		case _, ok := <-events:
			if !ok {
				return
			}
			markPending()
		case err, ok := <-errs:
			if !ok {
				return
			}
			d.log("DNS zone source: watch error: %v", err)
			if errors.Is(err, fsd.ErrOverflow) {
				// The kernel queue overflowed and may have dropped the change;
				// rebuild all inputs so the snapshot still converges.
				markPending()
			}
		case <-debounce.C:
			if pending {
				pending = false
				d.refreshDNSZones()
			}
		}
	}
}

// refreshDNSZones builds a zone snapshot from the structured DNS inputs and
// pushes it into the running embedded server. On an input failure the
// previous snapshot stays installed: a broken or half-written input must not
// blank DNS, and the next change (or file fallback reload) converges.
// Reports whether the snapshot is complete — every input read and every
// alias target resolved — so the resolution refresher knows to retry soon.
func (d *Daemon) refreshDNSZones() bool {
	server := d.dns.Load()
	if server == nil {
		return false
	}
	d.zonesMu.Lock()
	defer d.zonesMu.Unlock()
	z := dnsd.NewZoneSnapshot()

	if err := traefik.PinLocalDomains(z); err != nil {
		d.log("DNS zone refresh: %v", err)
		return false
	}

	complete := true
	aliasDecls, err := traefik.ScanRedirectAliases()
	if err != nil {
		d.log("DNS zone refresh: scan redirect aliases: %v", err)
		complete = false
	} else {
		for _, a := range traefik.ResolveAliases(aliasDecls) {
			if a.ResolveErr != nil || a.IP == "" {
				d.log("DNS zone refresh: alias %s -> %s unresolved: %v", a.Source, a.Target, a.ResolveErr)
				complete = false
				continue
			}
			z.PinExact(a.Source, a.IP)
		}
	}

	if err := traefik.SetConfiguredUpstreams(z); err != nil {
		d.log("DNS zone refresh: user config: %v", err)
		complete = false
	}

	if peers := d.peers.Load(); peers != nil {
		for _, p := range *peers {
			z.PinExact(p.Name.FQDN(), p.Addr.String())
		}
	}

	server.SetZones(z)
	return complete
}

// Resolution refresh cadence: addresses srv pins from upstream DNS (alias
// targets, the real address behind a fallback host srv shadows) follow their
// records on the slow interval, and a failed resolution — the network not up
// yet at boot, a resume, a network switch — is retried on the fast one.
const (
	resolutionRefreshInterval = 10 * time.Minute
	resolutionRetryInterval   = 30 * time.Second
)

// startResolutionRefresh keeps the upstream-resolved addresses current until
// the daemon stops. Resolved once at start, they used to stay whatever that
// first attempt produced: a boot before the network left a fallback or alias
// unresolved until the next daemon restart, and a target whose address
// changed kept being served the old one. The first pass runs on the retry
// interval, so a boot-time failure heals within seconds of the network.
func (d *Daemon) startResolutionRefresh() {
	d.background.Go(func() {
		wait := resolutionRetryInterval
		for {
			select {
			case <-d.ctx.Done():
				return
			case <-time.After(wait):
			}
			fallbacksOK := d.reconcileFallbacks()
			zonesOK := d.refreshDNSZones()
			wait = resolutionRefreshInterval
			if !fallbacksOK || !zonesOK {
				wait = resolutionRetryInterval
			}
		}
	})
}
