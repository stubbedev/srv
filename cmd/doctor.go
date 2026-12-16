package cmd

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/stubbedev/srv/internal/config"
	"github.com/stubbedev/srv/internal/constants"
	"github.com/stubbedev/srv/internal/daemon"
	"github.com/stubbedev/srv/internal/docker"
	"github.com/stubbedev/srv/internal/engine"
	"github.com/stubbedev/srv/internal/firewall"
	"github.com/stubbedev/srv/internal/metrics"
	"github.com/stubbedev/srv/internal/mkcert"
	"github.com/stubbedev/srv/internal/ops"
	"github.com/stubbedev/srv/internal/shell"
	"github.com/stubbedev/srv/internal/site"
	"github.com/stubbedev/srv/internal/traefik"
	"github.com/stubbedev/srv/internal/ui"
)

// =============================================================================
// doctor command
// =============================================================================

var doctorFlags struct {
	fixPerms bool
}

var doctorCmd = &cobra.Command{
	Use:   "doctor",
	Short: "Run diagnostic checks",
	Long: `Run diagnostic checks to identify common issues with your srv setup.

Checks performed:
  - config.yml validity (container engine, upstream DNS, parked paths)
  - Container engine (docker/podman) availability, Compose v2, socket
  - Required ports (80, 443, 15390)
  - Docker network existence
  - Traefik container status
  - Local SSL certificate validity
  - mkcert installation
  - Site metadata validity
  - .env host-loopback references in container-backed sites
  - Ownership of ~/.config/srv (use --fix-perms to repair)`,
	RunE: runDoctor,
}

func init() {
	doctorCmd.Flags().BoolVar(&doctorFlags.fixPerms, "fix-perms", false, "Interactively sudo chown ~/.config/srv back to the current user when files are root-owned")
	doctorCmd.GroupID = GroupSystem
	RootCmd.AddCommand(doctorCmd)
}

func runDoctor(cmd *cobra.Command, args []string) error {
	ui.Blank()
	ui.Info("Running diagnostics...")
	ui.Blank()

	issues := 0
	issues += checkUserConfig()
	engineIssues, engineUp := checkEngine()
	issues += engineIssues
	issues += checkFirewall()
	issues += checkPorts(engineUp)
	issues += checkDaemonService()

	// Every check below asks the runtime's API something. Against an
	// unreachable endpoint each one waits out its own timeout and then reports
	// the same failure the engine section already reported, so skip them: the
	// runtime is the finding.
	if !engineUp {
		ui.Bold("Network, Traefik, DNS, metrics")
		ui.IndentedDim(1, "skipped — the container runtime is unreachable")
		ui.Blank()
	} else {
		issues += checkNetwork()
		issues += checkTraefik()
		issues += checkDNS()
		issues += checkCertificates()
		issues += checkMetrics()
	}
	issues += checkSitesValid()
	issues += checkSiteEnvHostLoopback()
	issues += checkConfigDirOwnership(doctorFlags.fixPerms)

	// Summary
	ui.Blank()
	if issues == 0 {
		ui.Success("All checks passed!")
	} else {
		ui.Warn("%d issue(s) found", issues)
	}
	ui.Blank()

	// Exit nonzero so scripts and CI can act on a failing diagnosis.
	if issues > 0 {
		return fmt.Errorf("doctor found %d issue(s), listed above", issues)
	}
	return nil
}

// checkUserConfig validates config.yml through the same layer every other
// surface reads it through, so doctor reports exactly what srv will honour.
// Every value here is interpolated into a generated config file — dnsmasq.conf,
// a compose file — so an invalid one is not a cosmetic problem.
func checkUserConfig() int {
	ui.Bold("User config")
	cfg, err := config.Load()
	if err != nil {
		ui.IndentedError(1, "cannot load config: %v", err)
		ui.Blank()
		return 1
	}
	ui.IndentedDim(1, "%s", cfg.ConfigPath())

	if _, err := ops.UserConfig(); err != nil {
		// errors.Join renders one problem per line; keep that shape.
		for line := range strings.SplitSeq(err.Error(), "\n") {
			ui.IndentedError(1, "%s", line)
		}
		ui.IndentedDim(2, "srv falls back to defaults for the invalid values")
		ui.Blank()
		return 1
	}
	ui.IndentedSuccess(1, "valid")
	ui.Blank()
	return 0
}

// checkEngine verifies the configured container engine is installed, its API
// socket is reachable, and its compose implementation writes the labels srv
// filters on. Everything else in doctor assumes these hold.
func checkEngine() (int, bool) {
	eng := ops.Engine()
	ui.Bold("Container engine")
	ui.IndentedDim(1, "%s: %s (%s)", eng.Source, eng.Name, eng.Endpoint)

	if _, err := ops.ConfiguredEngine(); err != nil {
		ui.IndentedError(1, "%v", err)
		ui.IndentedDim(2, "ignoring it and using %s instead", eng.Name)
		ui.Blank()
		return 1, false
	}

	if !shell.Exists(eng.Binary) {
		ui.IndentedError(1, "%s is not on $PATH", eng.Binary)
		ui.Blank()
		return 1, false
	}

	issues := 0
	reachable := true
	if err := docker.EnsureRunning(); err != nil {
		ui.IndentedError(1, "%s is not running or its API is unreachable", eng.Name)
		reportUnreachable(eng)
		issues++
		reachable = false
	} else {
		ui.IndentedSuccess(1, "%s is running", eng.Name)
	}

	issues += checkComposeV2(eng)
	issues += checkPrivilegedPorts(eng)

	ui.Blank()
	return issues, reachable
}

// reportUnreachable explains an unreachable endpoint: a missing socket is a
// different problem from a socket that exists but refuses the connection, and
// when nothing was configured it is worth saying what else was probed.
func reportUnreachable(eng engine.Engine) {
	sock := eng.Socket()
	if sock == "" {
		ui.IndentedDim(2, "endpoint %s did not answer", eng.Endpoint)
		return
	}
	if _, err := os.Stat(sock); err != nil {
		ui.IndentedDim(2, "no socket at %s", sock)
		if eng.Name == engine.Podman {
			ui.IndentedDim(2, "enable it with: systemctl --user enable --now podman.socket")
		}
		if other, ok := engine.Detect(); ok && other.Name != eng.Name {
			ui.IndentedDim(2, "%s looks usable here — set container_engine: %s", other.Name, other.Name)
		}
	} else {
		ui.IndentedDim(2, "socket %s exists but refused the connection", sock)
	}
}

// checkComposeV2 asserts the engine's `compose` subcommand is Docker Compose v2.
// podman-compose (the Python reimplementation) labels containers
// io.podman.compose.project, so every lookup srv makes against
// com.docker.compose.project silently returns nothing — a failure mode worth
// naming up front rather than discovering as an empty site list.
func checkComposeV2(eng engine.Engine) int {
	// A dead endpoint makes the CLI retry, so this is bounded: doctor has to
	// finish and report, not hang on the runtime it is diagnosing.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := shell.RunQuietWithContext(ctx, eng.Binary, eng.ComposeArgs("version")...)
	if err != nil {
		ui.IndentedError(1, "`%s compose version` failed — Compose v2 is required", eng.Binary)
		return 1
	}
	if !strings.Contains(string(out), "Docker Compose version") {
		ui.IndentedError(1, "`%s compose` is not Docker Compose v2", eng.Binary)
		ui.IndentedDim(2, "reported: %s", strings.TrimSpace(string(out)))
		ui.IndentedDim(2, "srv filters on com.docker.compose.* labels, which only Compose v2 writes")
		return 1
	}
	ui.IndentedSuccess(1, "Docker Compose v2 available")
	return 0
}

// checkPrivilegedPorts reports the one genuine behavioural difference between a
// rootful and a rootless engine: Traefik binds 80/443, below the kernel's
// unprivileged floor. srv's DNS server deliberately lives above it (port
// 15353), so the daemon never needs the sysctl.
func checkPrivilegedPorts(eng engine.Engine) int {
	if !eng.Rootless() {
		return 0
	}
	start, err := os.ReadFile("/proc/sys/net/ipv4/ip_unprivileged_port_start")
	if err != nil {
		return 0 // Not Linux, or no procfs — nothing to assert.
	}
	floor, err := strconv.Atoi(strings.TrimSpace(string(start)))
	if err != nil || floor <= constants.PortHTTPS {
		return 0
	}
	ui.IndentedError(1, "rootless %s cannot bind ports below %d (srv needs 80, 443)", eng.Name, floor)
	ui.IndentedDim(2, "either run the engine rootful, or: sudo sysctl -w net.ipv4.ip_unprivileged_port_start=80")
	return 1
}

// checkFirewall checks firewall status and port accessibility.
func checkFirewall() int {
	issues := 0
	ui.Bold("Firewall")
	fwStatus := firewall.CheckPorts()

	if fwStatus.Firewall == firewall.FirewallNone {
		ui.IndentedDim(1, "No active firewall detected")
	} else {
		ui.IndentedDim(1, "Firewall: %s", fwStatus.Firewall)
		// Blocked 80/443 does not break srv: every local domain resolves to
		// 127.0.0.1 and loopback traffic never traverses the firewall. It only
		// stops *other* devices on the LAN from reaching a site, so report it
		// without counting it as an issue -- and name the command that
		// actually opens the ports, since plain `srv install` skips the step.
		if fwStatus.HTTPOpen {
			ui.IndentedSuccess(1, "Port 80 (HTTP) - open")
		} else {
			ui.IndentedDim(1, "Port 80 (HTTP) - blocked")
		}
		if fwStatus.HTTPSOpen {
			ui.IndentedSuccess(1, "Port 443 (HTTPS) - open")
		} else {
			ui.IndentedDim(1, "Port 443 (HTTPS) - blocked")
		}
		if !fwStatus.HTTPOpen || !fwStatus.HTTPSOpen {
			ui.IndentedDim(1, "Local sites are unaffected; run 'srv install --yes' to open 80/443 for other devices on the LAN")
		}
	}

	ui.Blank()
	return issues
}

// checkPorts verifies required ports are available or in use by srv.
func checkPorts(engineUp bool) int {
	issues := 0
	ui.Bold("Ports")

	type portInfo struct {
		port      int
		name      string
		ownedBy   bool
		container string // empty for the daemon-hosted DNS server
	}
	// One inspect each: the old table ran traefik.IsRunning four times (once
	// per port) plus the image-version probe, all against the same container.
	traefikRunning := traefik.IsRunning()
	traefikVersion := ""
	if traefikRunning {
		traefikVersion = docker.GetContainerImageVersion(docker.ContainerTraefik)
	}
	ports := []portInfo{
		{constants.PortHTTP, constants.PortNameHTTP, traefikRunning, docker.ContainerTraefik},
		{constants.PortHTTPS, constants.PortNameHTTPS, traefikRunning, docker.ContainerTraefik},
		{constants.PortInternal, constants.PortNameInternal, traefikRunning, docker.ContainerTraefik},
		{constants.PortDashboard, constants.PortNameDashboard, traefikRunning, docker.ContainerTraefik},
		{constants.PortDNS, constants.PortNameDNS, traefik.IsDNSRunning(), ""},
	}

	for _, p := range ports {
		if traefik.CheckPortAvailable(p.port) {
			ui.IndentedDim(1, ":%d (%s) - available", p.port, p.name)
			continue
		}

		if p.ownedBy {
			if p.container != "" && engineUp {
				ui.IndentedSuccess(1, ":%d (%s) - in use by srv [%s:%s]", p.port, p.name, p.container, traefikVersion)
			} else {
				ui.IndentedSuccess(1, ":%d (%s) - in use by the srv daemon (embedded DNS)", p.port, p.name)
			}
			continue
		}

		// Port is occupied by a foreign process — identify it.
		conflict := traefik.PortConflict{Port: p.port, Name: p.name, Process: shell.IdentifyPortProcess(strconv.Itoa(p.port))}
		if conflict.Process != "" {
			ui.IndentedWarn(1, ":%d (%s) - in use by %s", p.port, p.name, conflict.Process)
		} else {
			ui.IndentedWarn(1, ":%d (%s) - in use by an unknown process", p.port, p.name)
		}
		ui.IndentedDim(2, "stop it with: %s", conflict.StopHint())
		issues++
	}

	ui.Blank()
	return issues
}

// checkNetwork verifies Docker network exists.
func checkNetwork() int {
	ui.Bold("Docker Network")
	cfg, err := config.Load()
	if err != nil {
		ui.IndentedError(1, "Failed to load config: %v", err)
		ui.Blank()
		return 1
	}

	if docker.NetworkExists(cfg.NetworkName) {
		ui.IndentedSuccess(1, "Network '%s' exists", cfg.NetworkName)
	} else {
		ui.IndentedWarn(1, "Network '%s' does not exist", cfg.NetworkName)
		ui.IndentedDim(1, "Run 'srv install' to create it")
		ui.Blank()
		return 1
	}

	ui.Blank()
	return 0
}

// checkTraefik verifies Traefik container is running.
func checkTraefik() int {
	ui.Bold("Traefik")
	if traefik.IsRunning() {
		ui.IndentedSuccess(1, "Container is running")
		ui.Blank()
		return 0
	}

	ui.IndentedWarn(1, "Container is not running")
	ui.IndentedDim(1, "Run 'srv install' to start")
	ui.Blank()
	return 1
}

// checkDaemonService reports which service-manager unit runs the daemon, and
// flags the double install (srv's unit next to brew services') whose two
// daemons race over the single-instance lock.
func checkDaemonService() int {
	ui.Bold("Daemon service")
	defer ui.Blank()
	sup, err := daemon.ActiveSupervisor()
	switch {
	case err != nil:
		ui.IndentedWarn(1, "%v", err)
		return 1
	case sup == daemon.SupervisorNone:
		ui.IndentedDim(1, "Not installed — 'srv daemon install' (or 'srv install') starts the daemon at login")
		return 0
	default:
		ui.IndentedSuccess(1, "Installed via %s", sup)
		return 0
	}
}

// checkDNS verifies DNS server status and configuration.
func checkDNS() int {
	issues := 0
	ui.Bold("DNS Server")

	// Check if there are any local domains registered
	localDomains, _ := traefik.LoadLocalDomains()
	hasLocalDomains := len(localDomains) > 0

	if traefik.IsDNSRunning() {
		ui.IndentedSuccess(1, "Embedded DNS server is running (srv daemon)")

		// Only check DNS resolution if there are local domains to test against
		if hasLocalDomains {
			testDomain := localDomains[0]
			if traefik.CheckDNS(testDomain) {
				ui.IndentedSuccess(1, "Responding to queries")
			} else {
				ui.IndentedWarn(1, "Not responding to queries")
				issues++
			}

			issues += reportResolverRouting(1)
			issues += reportSystemResolution(traefik.DiagnoseSystemResolution(localDomains), len(localDomains), 1)
		} else {
			ui.IndentedDim(1, "No local domains registered")
		}
	} else {
		// DNS not running is only an issue if there are local domains
		if hasLocalDomains {
			ui.IndentedWarn(1, "Embedded DNS server is not running")
			ui.IndentedDim(1, "It is hosted by the srv daemon — run 'srv daemon install' (or 'srv install') to start it")
			issues++
		} else {
			ui.IndentedDim(1, "Not running (no local domains registered)")
		}
	}

	ui.Blank()
	return issues
}

// reportSystemResolution prints how the system resolver treats srv's domains
// (see traefik.DiagnoseSystemResolution) and returns the number of issues.
// Shared by doctor and install, so both give the same diagnosis and the same
// fixes. Each cause is reported on its own, and when several apply — a
// bypassed systemd-resolved and mDNS interception of .local, say — every
// fix is listed, since fixing one leaves the other broken.
func reportSystemResolution(r traefik.SystemResolution, total, level int) int {
	if r.OK() {
		ui.IndentedSuccess(level, "System DNS configured (%d domain(s) resolve)", total)
		return 0
	}
	issues := 0
	if r.Bypass != nil {
		reportResolvedBypass(r.Bypass, level)
		issues++
	}
	if len(r.Unresolved) > 0 {
		ui.IndentedWarn(level, "System DNS not resolving: %s", strings.Join(r.Unresolved, ", "))
		if r.Bypass != nil {
			ui.IndentedDim(level, "Caused by the resolv.conf bypass above.")
		} else {
			ui.IndentedDim(level, "Re-run 'srv install' to repair the resolver routing")
			issues++
		}
	}
	if len(r.MDNSLocal) > 0 {
		ui.IndentedWarn(level, ".local handed to mDNS before DNS: %s", strings.Join(r.MDNSLocal, ", "))
		ui.IndentedDim(level, "nsswitch.conf's hosts line stops at an mdns module with [NOTFOUND=return],")
		ui.IndentedDim(level, "so glibc programs (curl, Firefox) never ask srv's DNS for these names.")
		ui.IndentedDim(level, "Fastest fix: use a .test domain (no mDNS conflict, zero config).")
		ui.IndentedDim(level, "To keep .local: put 'resolve' or 'dns' ahead of the mdns module (NixOS: services.avahi.nssmdns4 = false).")
		issues++
	}
	return issues
}

// reportResolverRouting checks that systemd-resolved routes srv's domains
// the way this resolved should (traefik.CheckResolvedRouting) and returns the
// number of issues. The first line of the finding is the warning; the rest
// (the files a managed configuration must generate) follow as detail.
func reportResolverRouting(level int) int {
	err := traefik.CheckResolvedRouting()
	if err == nil {
		return 0
	}
	first, rest, _ := strings.Cut(err.Error(), "\n")
	ui.IndentedWarn(level, "%s", first)
	for line := range strings.Lines(rest) {
		ui.IndentedDim(level, "%s", strings.TrimRight(line, "\n"))
	}
	return 1
}

// reportResolvedBypass explains a bypassed systemd-resolved and its fix.
func reportResolvedBypass(b *traefik.ResolvedBypassError, level int) {
	ui.IndentedWarn(level, "%s", b.Summary())
	ui.IndentedDim(level, "Fix: %s", b.Fix())
	if b.Fixable {
		ui.IndentedDim(level, "Or run 'srv install --yes' to let srv do it (upstream servers stay the same).")
	}
}

// checkMetrics flags the common "route live, backend dead" case: the metrics
// stack was enabled (its routes/cert/DNS persist) but its containers are not
// running — so grafana.local / prometheus.local return 502. Only reports when
// the stack is configured at all; an unused metrics feature is silent.
func checkMetrics() int {
	cfg, err := config.Load()
	if err != nil || !metrics.IsConfigured(cfg) {
		return 0
	}
	ui.Bold("Metrics")
	prom := docker.IsContainerRunning(metrics.PrometheusContainer)
	graf := docker.IsContainerRunning(metrics.GrafanaContainer)
	if prom && graf {
		ui.IndentedSuccess(1, "Stack running (https://%s)", metrics.GrafanaDomain)
		ui.Blank()
		return 0
	}
	ui.IndentedWarn(1, "Routes configured but stack not running — grafana.local/prometheus.local will 502")
	ui.IndentedDim(1, "Run 'srv metrics enable' (or 'srv install') to start it")
	ui.Blank()
	return 1
}

// checkCertificates verifies the local CA and certificate status. The mkcert
// engine is vendored into srv, so the only failure mode left is a host with
// no resolvable CA directory.
func checkCertificates() int {
	issues := 0
	ui.Bold("Local SSL Certificates")

	if err := traefik.CheckMkcert(); err != nil {
		ui.IndentedWarn(1, "local CA unavailable")
		ui.IndentedDim(1, "%v", err)
		ui.Blank()
		return 1
	}

	ui.IndentedSuccess(1, "local TLS engine ready (mkcert vendored)")

	if traefik.CAExists() {
		ui.IndentedSuccess(1, "local CA created (%s)", mkcert.CAROOT())
		issues += checkCATrust()
	} else {
		ui.IndentedWarn(1, "local CA not created yet")
		ui.IndentedDim(1, "CA will be created and trusted on first 'srv install' or 'srv add --local'")
		issues++
	}

	issues += checkCertificateExpiry()

	ui.Blank()
	return issues
}

func checkCATrust() int {
	trusted, err := mkcert.SystemTrusted()
	switch {
	case err != nil:
		ui.IndentedWarn(1, "could not check the local CA against the system trust store")
		ui.IndentedDim(1, "%v", err)
		return 1
	case !trusted:
		ui.IndentedWarn(1, "local CA is not trusted by the system trust store")
		ui.IndentedDim(1, "Run 'srv install' to enroll it")
		return 1
	default:
		ui.IndentedSuccess(1, "local CA trusted by the system trust store")
		return 0
	}
}

// checkCertificateExpiry checks for expired or expiring certificates.
func checkCertificateExpiry() int {
	certs := traefik.ListLocalCerts()
	if len(certs) == 0 {
		ui.IndentedDim(1, "No local certificates (generated when adding local sites)")
		return 0
	}

	expired := 0
	expiringSoon := 0
	for _, cert := range certs {
		switch cert.Status() {
		case traefik.CertStatusExpired:
			expired++
		case traefik.CertStatusExpiring:
			expiringSoon++
		}
	}

	if expired > 0 {
		ui.IndentedError(1, "%d certificate(s) EXPIRED", expired)
		ui.IndentedDim(1, "Certificates auto-renew on 'srv start'")
		return 1
	}

	if expiringSoon > 0 {
		ui.IndentedWarn(1, "%d certificate(s) expiring soon", expiringSoon)
		return 1
	}

	ui.IndentedSuccess(1, "%d certificate(s) valid", len(certs))
	return 0
}

// checkSitesValid validates every site's metadata.yml so users learn about
// hand-edits that won't be hot-reloaded before they hit an error at runtime.
func checkSitesValid() int {
	ui.Bold("Site Metadata")
	sites, err := site.ListBasic()
	if err != nil {
		ui.IndentedWarn(1, "Could not list sites: %v", err)
		ui.Blank()
		return 1
	}
	if len(sites) == 0 {
		ui.IndentedDim(1, "No sites registered")
		ui.Blank()
		return 0
	}
	issues := 0
	for _, s := range sites {
		// ListBasic already parsed every metadata.yml; re-reading each file
		// doubled the cost of the check.
		meta := s.Metadata()
		if meta == nil {
			ui.IndentedWarn(1, "%s: unreadable metadata", s.Name)
			issues++
			continue
		}
		if err := site.ValidateMetadata(meta); err != nil {
			ui.IndentedWarn(1, "%s: %v", s.Name, err)
			issues++
			continue
		}
	}
	if issues == 0 {
		ui.IndentedSuccess(1, "%d site(s) valid", len(sites))
	}
	ui.Blank()
	return issues
}

// checkSiteEnvHostLoopback scans every container-backed site's `.env` for
// host-loopback references that won't resolve from inside the container.
// Applies to every site whose app code runs in a container with its own
// loopback namespace (compose, dockerfile).
//
// Heuristics:
//   - lines matching `*_HOST(S)?=...127.0.0.1` or `*_ENDPOINT=...://127.0.0.1...`
//   - commented lines (starting with #) are skipped
//   - case-insensitive variable name match
func checkSiteEnvHostLoopback() int {
	ui.Bold(".env host references")
	sites, err := site.ListBasic()
	if err != nil {
		ui.IndentedWarn(1, "Could not list sites: %v", err)
		ui.Blank()
		return 1
	}

	totalHits := 0
	checked := 0
	for _, s := range sites {
		if s.Type == site.SiteTypeStatic {
			continue
		}
		hits, scanErr := scanEnvForHostLoopback(filepath.Join(s.Dir, ".env"))
		if scanErr != nil {
			ui.IndentedWarn(1, "%s: could not scan .env: %v", s.Name, scanErr)
			continue
		}
		if len(hits) == 0 {
			continue
		}
		checked++
		ui.IndentedWarn(1, "%s: %d .env entr%s point at 127.0.0.1", s.Name, len(hits), plural(len(hits), "y", "ies"))
		for _, h := range hits {
			ui.IndentedDim(2, "%s", h)
		}
		totalHits += len(hits)
	}

	if totalHits == 0 {
		ui.IndentedDim(1, "No host-loopback references found in site .env files")
		ui.Blank()
		return 0
	}

	ui.Blank()
	ui.IndentedDim(1, "These sites run in a container; 127.0.0.1 inside the container is the container itself.")
	ui.IndentedDim(1, "Fix one of:")
	ui.IndentedDim(2, "(a) rewrite to host.docker.internal — works because srv adds extra_hosts")
	ui.IndentedDim(2, "(b) attach the site's container to the host service's docker network and use its container name")
	ui.IndentedDim(2, "    srv network attach <site> <docker-network>")
	ui.Blank()
	return checked
}

func plural(n int, singular, pluralForm string) string {
	if n == 1 {
		return singular
	}
	return pluralForm
}

// envLoopbackPattern matches "<NAME>=<value containing 127.0.0.1>" where NAME
// is a typical host-pointing config key. Tolerates whitespace and quoted
// values. Anchored to start-of-line so commented entries (#…) skip.
var envLoopbackPattern = regexp.MustCompile(`(?i)^\s*([A-Z][A-Z0-9_]*?)(_HOST|_HOSTS|_ENDPOINT|_URL|_DSN|_URI)\s*=\s*[\"']?[^\"'\n]*127\.0\.0\.1`)

func scanEnvForHostLoopback(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var hits []string
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if envLoopbackPattern.MatchString(line) {
			hits = append(hits, trimmed)
		}
	}
	// A read error or an over-long line would otherwise end the scan as if it
	// had finished cleanly, hiding env entries the check exists to find.
	if err := scanner.Err(); err != nil {
		return hits, fmt.Errorf("scanning %s: %w", path, err)
	}
	return hits, nil
}

// checkConfigDirOwnership walks ~/.config/srv looking for root-owned files
// when the current user is not root. Such files break every subsequent write
// (site metadata, generated Dockerfile, compose YAML). With --fix-perms it
// prompts the user once and runs `sudo chown -R <user>:<group> <root>`.
//
// Skipped on non-Linux/Darwin platforms where os.Stat doesn't yield Unix
// uid/gid info.
func checkConfigDirOwnership(fix bool) int {
	ui.Bold("Config dir ownership")

	if currentUID() == 0 {
		ui.IndentedDim(1, "Running as root — ownership checks skipped")
		ui.Blank()
		return 0
	}

	cfg, err := config.Load()
	if err != nil {
		ui.IndentedWarn(1, "Could not load config: %v", err)
		ui.Blank()
		return 1
	}

	wrong, err := findRootOwnedPaths(cfg.Root)
	if err != nil {
		ui.IndentedWarn(1, "Could not walk config dir: %v", err)
		ui.Blank()
		return 1
	}
	if len(wrong) == 0 {
		ui.IndentedSuccess(1, "All files in %s are owned by the current user", cfg.Root)
		ui.Blank()
		return 0
	}

	ui.IndentedWarn(1, "%d path(s) in %s are root-owned", len(wrong), cfg.Root)
	preview := wrong
	if len(preview) > 5 {
		preview = preview[:5]
	}
	for _, p := range preview {
		ui.IndentedDim(2, "%s", p)
	}
	if len(wrong) > len(preview) {
		ui.IndentedDim(2, "… and %d more", len(wrong)-len(preview))
	}

	if !fix {
		ui.IndentedDim(1, "Re-run with --fix-perms to chown them back to the current user")
		ui.Blank()
		return 1
	}

	if err := sudoChownTree(cfg.Root); err != nil {
		ui.IndentedError(1, "chown failed: %v", err)
		ui.Blank()
		return 1
	}
	ui.IndentedSuccess(1, "Repaired ownership of %s", cfg.Root)
	ui.Blank()
	return 0
}

// findRootOwnedPaths walks root and collects paths whose owning uid is 0 (or
// whose uid does not match the current user). Stops after collecting a small
// cap so we don't blow up on misconfigured systems with thousands of files.
func findRootOwnedPaths(root string) ([]string, error) {
	const maxFindings = 256
	uid := currentUID()
	if uid < 0 {
		// No meaningful uid (Windows, or a platform that cannot report one).
		// Converting a negative uid would wrap to 4294967295 and flag every
		// file as wrongly-owned, offering to chown the whole tree.
		return nil, nil
	}
	currentUser := uint32(uid) //nolint:gosec // G115: the uid < 0 case returned above, and a uid is 32-bit
	var hits []string
	if _, err := os.Stat(root); os.IsNotExist(err) {
		return nil, nil
	}
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil //nolint:nilerr // best-effort; skip unreadable entries
		}
		if len(hits) >= maxFindings {
			return filepath.SkipDir
		}
		if uid, ok := statUID(info); ok && uid != currentUser {
			hits = append(hits, path)
		}
		return nil
	})
	return hits, err
}

// sudoChownTree runs `sudo chown -R <uid>:<gid> <root>` so the entire srv
// config tree returns to the invoking user's ownership. Uses the shared
// shell.Default runner so tests can swap it.
func sudoChownTree(root string) error {
	user := fmt.Sprintf("%d:%d", currentUID(), currentGID())
	return shell.Default.SudoRun("chown", "-R", user, root)
}

// =============================================================================
// update command
// =============================================================================

var updateCmd = &cobra.Command{
	Use:   "update",
	Short: "Update the Traefik image",
	Long: `Pull the latest Traefik image and recreate its container.

DNS is served by the srv daemon's embedded server, not a container, so
Traefik is the one image this stack still pulls. This ensures you're
running the latest version with security patches and new features.`,
	RunE: runUpdate,
}

func init() {
	updateCmd.GroupID = GroupSystem
	RootCmd.AddCommand(updateCmd)
}

func runUpdate(cmd *cobra.Command, args []string) error {
	if err := docker.EnsureRunning(); err != nil {
		return err
	}

	// Pull the one image the stack still needs: DNS is served by the srv
	// daemon's embedded server, not a container.
	ui.Info("Pulling latest images...")
	progress := func(update string) { ui.VerboseLog("pull: %s", update) }
	if err := docker.Pull(docker.ImageTraefik, progress); err != nil {
		return fmt.Errorf("failed to pull Traefik image: %w", err)
	}

	// Recreate containers if running
	if traefik.IsRunning() {
		ui.Info("Recreating containers...")
		if err := traefik.RecreateTraefik(); err != nil {
			return fmt.Errorf("failed to recreate containers: %w", err)
		}
		ui.Success("Traefik updated and restarted")
	} else {
		ui.Success("Images updated")
		ui.Dim("Run 'srv install' to start containers")
	}

	return nil
}

// =============================================================================
// version command
// =============================================================================

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Show version info",
	Run: func(cmd *cobra.Command, args []string) {
		ui.Info("srv %s", Version)
		if Commit != constants.DefaultCommit {
			ui.Dim("Commit: %s", Commit)
		}
		if BuildDate != constants.DefaultBuildDate {
			ui.Dim("Built:  %s", BuildDate)
		}
	},
}

func init() {
	RootCmd.AddCommand(versionCmd)
}
