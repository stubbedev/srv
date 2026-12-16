// Package traefik handles Traefik configuration generation and management.
package traefik

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/stubbedev/srv/internal/config"
	"github.com/stubbedev/srv/internal/constants"
	"github.com/stubbedev/srv/internal/docker"
	"github.com/stubbedev/srv/internal/fsutil"
	"github.com/stubbedev/srv/internal/ops"
	"github.com/stubbedev/srv/internal/platform"
	"github.com/stubbedev/srv/internal/yamlpatch"
)

// TraefikYML is the static Traefik configuration template.
const TraefikYML = `api:
  dashboard: true
  insecure: true
  disableDashboardAd: true

log:
  level: INFO

accessLog:
  filePath: /etc/traefik/logs/access.log
  bufferingSize: 100
  filters:
    statusCodes:
      - "200-299"
      - "400-599"

tracing:
  serviceName: traefik

entryPoints:
  web:
    address: ":80"
    http:
      redirections:
        entryPoint:
          to: websecure
          scheme: https
  websecure:
    address: ":443"
  internal:
    address: ":88"
  traefik:
    address: ":15390"

providers:
  # endpoint and network are filled in per machine by renderTraefikTemplate: a
  # unix socket is bind-mounted to /var/run/docker.sock whichever runtime it
  # came from, and a remote daemon is pointed at directly.
  docker:
    exposedByDefault: false
    endpoint: ""
    network: ""
  file:
    directory: /etc/traefik/conf
    watch: true

certificatesResolvers:
  letsencrypt:
    acme:
      email: ""
      storage: /etc/traefik/certs/acme.json
      httpChallenge:
        entryPoint: web
`

// Typed model for traefik/docker-compose.yml. Building the document from these
// structs and marshalling once means every interpolated value (network name,
// sites dir, dnsmasq credentials) is YAML-encoded as a scalar — none of them
// can break the document or inject keys, regardless of special characters.
type composeLogging struct {
	Driver string `yaml:"driver"`
}

type composeService struct {
	Image         string          `yaml:"image"`
	ContainerName string          `yaml:"container_name"`
	Restart       string          `yaml:"restart"`
	NetworkMode   string          `yaml:"network_mode,omitempty"`
	Ports         []string        `yaml:"ports,omitempty"`
	Environment   []string        `yaml:"environment,omitempty"`
	Volumes       []string        `yaml:"volumes,omitempty"`
	Networks      []string        `yaml:"networks,omitempty"`
	Logging       *composeLogging `yaml:"logging,omitempty"`
}

type composeNetwork struct {
	Name     string `yaml:"name"`
	External bool   `yaml:"external"`
}

type composeFile struct {
	Services map[string]*composeService `yaml:"services"`
	Networks map[string]composeNetwork  `yaml:"networks"`
}

// DockerComposeTemplate renders traefik/docker-compose.yml: the Traefik
// service plus nothing else — DNS is served by the srv daemon's embedded
// server (internal/dnsd), not a container, so there is no dns service to
// configure and no credentials to mount.
// The document is built from typed structs and marshalled once, so paths are
// encoded as YAML scalars — no string substitution into YAML, no injection
// surface.
//
// On Linux, Traefik uses network_mode: host to access localhost services
// directly. This lets 'srv proxy' reach services bound to 127.0.0.1 without
// code changes. The custom Docker network still backs container-to-container
// communication (containers connect to it and publish ports Traefik reaches via
// localhost).
func DockerComposeTemplate(networkName, sitesDir string) (string, error) {
	traefikSvc := &composeService{
		Image:         docker.ImageTraefik,
		ContainerName: docker.ContainerTraefik,
		Restart:       "unless-stopped",
		Volumes: []string{
			"./conf/traefik.yml:/etc/traefik/traefik.yml:ro",
			"./conf:/etc/traefik/conf:ro",
			"./certs:/etc/traefik/certs",
			"./logs:/etc/traefik/logs",
			sitesDir + ":/etc/traefik/sites:ro",
		},
	}

	// A unix socket is bind-mounted so the container always sees it at the same
	// path; a remote endpoint (tcp://) has nothing to mount and is reached over
	// the network instead — renderTraefikTemplate points the provider at it.
	if mount := ops.Engine().SocketMount(); mount != "" {
		traefikSvc.Volumes = append([]string{mount}, traefikSvc.Volumes...)
	}

	if platform.IsLinux() {
		// Host network mode gives Traefik direct access to localhost services;
		// it cannot publish ports or join custom networks.
		traefikSvc.NetworkMode = "host"
	} else {
		// Mac/Windows: publish the host ports and join the shared network.
		traefikSvc.Ports = []string{constants.PortMapHTTP, constants.PortMapHTTPS, constants.PortMapInternal, constants.PortMapDashboard}
		traefikSvc.Networks = []string{"traefik"}
	}

	doc := composeFile{
		Services: map[string]*composeService{
			"traefik": traefikSvc,
		},
		Networks: map[string]composeNetwork{
			"traefik": {Name: networkName, External: true},
		},
	}

	data, err := yaml.Marshal(&doc)
	if err != nil {
		return "", fmt.Errorf("failed to marshal docker-compose: %w", err)
	}
	return string(data), nil
}

// writeTraefikCompose regenerates traefik/docker-compose.yml from the current
// template. It is idempotent — the content is stable across calls — and exists
// so callers other than EnsureConfig (notably ReloadDNS) can pick up template
// changes such as a newly added bind mount without a full reinstall.
func writeTraefikCompose(cfg *config.Config) error {
	composeYML, err := DockerComposeTemplate(cfg.NetworkName, cfg.SitesDir)
	if err != nil {
		return err
	}
	return fsutil.AtomicWriteFile(cfg.TraefikComposePath(), []byte(composeYML), constants.FilePermDefault)
}

// readEnvFile reads the env.traefik file and returns its key/value pairs.
// Returns an empty map if the file does not exist.
func readEnvFile(path string) map[string]string {
	f, err := os.Open(path)
	if err != nil {
		return map[string]string{}
	}
	defer func() { _ = f.Close() }()
	parsed, err := parseEnvFile(f)
	if err != nil {
		return map[string]string{}
	}
	return parsed
}

// writeEnvFile persists a key/value map to path as a .env file atomically
// with 0600 permissions so credentials are not world-readable.
func writeEnvFile(path string, envMap map[string]string) error {
	// Produce deterministic output by sorting keys.
	keys := make([]string, 0, len(envMap))
	for k := range envMap {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	var content strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&content, "%s=%s\n", k, quoteEnvValue(envMap[k]))
	}

	// Write atomically so a crash mid-write never produces a partial file.
	if err := fsutil.AtomicWriteFile(path, []byte(content.String()), constants.FilePermACME); err != nil {
		return fmt.Errorf("failed to write env file: %w", err)
	}
	return nil
}

// quoteEnvValue keeps write and parse inverses of each other: parse strips
// one matching outer quote pair, so any value that would not survive that —
// or that dotenv consumers (compose env_file) would split on — is written
// wrapped in double quotes. Stripping is positional, so embedded quotes
// round-trip unharmed.
func quoteEnvValue(v string) string {
	if v == "" ||
		strings.ContainsAny(v, " \t\r\n#") ||
		strings.HasPrefix(v, `"`) ||
		(strings.HasPrefix(v, "'") && strings.HasSuffix(v, "'")) {
		return `"` + v + `"`
	}
	return v
}

// DnsmasqConf is the initial dnsmasq configuration (no domains).
// Domains are added dynamically via UpdateDnsmasqConfig(). It must stay
// byte-identical to buildDnsmasqConf(nil, nil, nil) so a fresh
// install does not see a spurious config change on the first domain add.
//
// Exact (non-wildcard) domains live in the hostsdir, which dnsmasq auto-reloads
// without a restart; only wildcard domains land in this file.
const DnsmasqConf = `# Local domains managed by srv
# Do not edit manually - changes will be overwritten

# Exact (non-wildcard) domains are auto-reloaded from this directory
hostsdir=/etc/dnsmasq.hosts

# No wildcard domains registered

# Other queries go to the host's uplink resolvers (config.yml upstream_dns overrides)
`

// EnsureConfig ensures all Traefik configuration files exist.
// If traefik.yml exists, it merges user customizations with the template.
func EnsureConfig(email string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	// Create directories
	dirs := []string{
		cfg.TraefikDir,
		cfg.TraefikConfDir(),
		filepath.Join(cfg.TraefikDir, constants.CertsSubdir),
		filepath.Join(cfg.TraefikDir, constants.LogsSubdir),
		filepath.Join(cfg.TraefikDir, constants.DnsmasqHostsDir),
		cfg.SitesDir,
	}
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, constants.DirPermDefault); err != nil {
			return fmt.Errorf("failed to create directory %s: %w", dir, err)
		}
	}

	// Write or merge traefik.yml
	traefikPath := filepath.Join(cfg.TraefikConfDir(), "traefik.yml")
	if err := writeOrMergeTraefikYML(traefikPath, cfg.NetworkName, email); err != nil {
		return err
	}

	// Write traefik-dynamic.yml atomically (Traefik watches the conf dir) —
	// preserving the TLS cert list on re-init, same as dnsmasq.conf below. On
	// first run write the blank template; afterwards regenerate from the
	// on-disk site certs. Writing the blank form on re-init wiped every site's
	// mkcert certificate, so the ReconcileVersion an upgrade triggers left
	// Traefik serving its default self-signed cert — a cert error on every
	// site — until the next `srv install` ran ForceReload per site.
	dynamicPath := filepath.Join(cfg.TraefikConfDir(), "traefik-dynamic.yml")
	if _, statErr := os.Stat(dynamicPath); os.IsNotExist(statErr) {
		if err := fsutil.AtomicWriteFile(dynamicPath, []byte(renderDynamicConfig(nil)), constants.FilePermDefault); err != nil {
			return fmt.Errorf("failed to write traefik-dynamic.yml: %w", err)
		}
	} else if err := UpdateDynamicConfig(); err != nil {
		return fmt.Errorf("failed to refresh traefik-dynamic.yml: %w", err)
	}

	// Write docker-compose.yml
	composeYML, err := DockerComposeTemplate(cfg.NetworkName, cfg.SitesDir)
	if err != nil {
		return err
	}
	composePath := cfg.TraefikComposePath()
	if err := fsutil.AtomicWriteFile(composePath, []byte(composeYML), constants.FilePermDefault); err != nil {
		return fmt.Errorf("failed to write docker-compose.yml: %w", err)
	}

	// Write dnsmasq.conf — preserve registered domains on re-init.
	// On first run the file does not exist, so write the blank template.
	// On subsequent runs call UpdateDnsmasqConfig so existing domain
	// entries are regenerated from local-domains.txt rather than wiped.
	dnsmasqPath := filepath.Join(cfg.TraefikDir, constants.DnsmasqConfFile)
	if _, statErr := os.Stat(dnsmasqPath); os.IsNotExist(statErr) {
		if err := fsutil.AtomicWriteFile(dnsmasqPath, []byte(DnsmasqConf), constants.FilePermDefault); err != nil {
			return fmt.Errorf("failed to write dnsmasq.conf: %w", err)
		}
		// Seed an (empty but non-empty-file) hosts file so dnsmasq's hostsdir
		// has something to read on first start.
		hostsPath := filepath.Join(cfg.TraefikDir, constants.DnsmasqHostsDir, constants.DnsmasqHostsFile)
		if err := fsutil.AtomicWriteFile(hostsPath, []byte(buildDnsmasqHosts(nil)), constants.FilePermDefault); err != nil {
			return fmt.Errorf("failed to write dnsmasq hosts file: %w", err)
		}
	} else {
		if err := UpdateDnsmasqConfig(); err != nil {
			return fmt.Errorf("failed to refresh dnsmasq.conf: %w", err)
		}
	}

	// Create acme.json with proper permissions
	acmePath := filepath.Join(cfg.TraefikDir, constants.CertsSubdir, constants.ACMEJSONFile)
	if _, err := os.Stat(acmePath); os.IsNotExist(err) {
		if err := fsutil.AtomicWriteFile(acmePath, []byte("{}"), constants.FilePermACME); err != nil {
			return fmt.Errorf("failed to create acme.json: %w", err)
		}
	}

	return nil
}

// managedTraefikSections are the top-level keys that srv owns. The template
// is authoritative for these; any user edits in the existing file are replaced.
var managedTraefikSections = []string{"providers", "certificatesResolvers"}

// writeOrMergeTraefikYML writes the traefik.yml file, merging with existing config if present.
// Managed sections (providers, certificatesResolvers) are always taken from the template.
// entryPoints are merged: user additions preserved, web/websecure/internal ensured from template.
// All other top-level keys (api, log, metrics, tracing, experimental, tls, …) are preserved
// verbatim from the existing file. If the existing file is malformed YAML, the call fails
// rather than silently overwriting it — the user's customizations are too valuable to drop.
func writeOrMergeTraefikYML(path, networkName, email string) error {
	// Render the template by setting networkName/email structurally rather than
	// by textual substitution: email is user-supplied, so splicing it into the
	// YAML text could break the document or inject sibling keys. yamlpatch.Set
	// encodes each value as a YAML scalar node, which is injection-safe.
	templateYML, err := renderTraefikTemplate(networkName, email)
	if err != nil {
		return err
	}

	// Check if file exists
	existingData, err := os.ReadFile(path)
	if err != nil {
		// File doesn't exist, write fresh
		if os.IsNotExist(err) {
			return fsutil.AtomicWriteFile(path, templateYML, constants.FilePermDefault)
		}
		return fmt.Errorf("failed to read existing traefik.yml: %w", err)
	}

	// Parse existing config — refuse to clobber a file we cannot parse.
	var existing map[string]any
	if err := yaml.Unmarshal(existingData, &existing); err != nil {
		return fmt.Errorf("existing traefik.yml at %s is not valid YAML: %w\n(refusing to overwrite — fix the file or delete it to regenerate)", path, err)
	}

	// Parse template config
	var template map[string]any
	if err := yaml.Unmarshal(templateYML, &template); err != nil {
		return fmt.Errorf("failed to parse template: %w", err)
	}

	// Merge configs
	merged := mergeTraefikConfigs(existing, template)

	// Marshal back to YAML
	output, err := yaml.Marshal(merged)
	if err != nil {
		return fmt.Errorf("failed to marshal merged config: %w", err)
	}

	return fsutil.AtomicWriteFile(path, output, constants.FilePermDefault)
}

// traefikMetricsBlock is the prometheus exporter section that `srv metrics
// enable` adds to the static traefik.yml and `srv metrics disable` removes.
// It is not part of the base template so Traefik does not accumulate metrics
// state when the stack is off.
var traefikMetricsBlock = map[string]any{
	"prometheus": map[string]any{
		"addEntryPointsLabels": true,
		"addServicesLabels":    true,
		"addRoutersLabels":     true,
		"buckets":              []any{0.1, 0.3, 1.2, 5.0},
	},
}

// SetMetricsExporter adds or removes the prometheus metrics block in the
// static traefik.yml. Returns true when the file changed; the caller must
// then restart Traefik, since static config is only read at startup.
// When enabling, an existing user-customised metrics section is left alone.
func SetMetricsExporter(enabled bool) (changed bool, err error) {
	cfg, err := config.Load()
	if err != nil {
		return false, err
	}
	path := filepath.Join(cfg.TraefikConfDir(), "traefik.yml")
	doc := map[string]any{}
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		if err := yaml.Unmarshal(data, &doc); err != nil {
			return false, fmt.Errorf("existing traefik.yml at %s is not valid YAML: %w", path, err)
		}
		if doc == nil {
			doc = map[string]any{}
		}
	case os.IsNotExist(err):
		// Not initialized yet — write just the metrics key; the next
		// EnsureConfig merge fills in the rest of the template around it.
	default:
		return false, fmt.Errorf("read traefik.yml: %w", err)
	}
	if setMetricsKey(doc, enabled) {
		out, err := yaml.Marshal(doc)
		if err != nil {
			return false, err
		}
		if err := os.MkdirAll(filepath.Dir(path), constants.DirPermDefault); err != nil {
			return false, err
		}
		if err := fsutil.AtomicWriteFile(path, out, constants.FilePermDefault); err != nil {
			return false, err
		}
		return true, nil
	}
	return false, nil
}

// setMetricsKey toggles the metrics key on a parsed traefik.yml document.
// Returns true if the document was modified.
func setMetricsKey(doc map[string]any, enabled bool) bool {
	_, has := doc["metrics"]
	if has == enabled {
		return false
	}
	if enabled {
		doc["metrics"] = traefikMetricsBlock
	} else {
		delete(doc, "metrics")
	}
	return true
}

// renderTraefikTemplate parses the static-config template and sets the
// docker-provider network and ACME email by dotted path. Using yamlpatch (the
// YAML AST) instead of string replacement keeps untrusted values (email)
// encoded as scalars so they cannot alter the document structure.
func renderTraefikTemplate(networkName, email string) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(TraefikYML), &doc); err != nil {
		return nil, fmt.Errorf("failed to parse traefik.yml template: %w", err)
	}
	if err := yamlpatch.SetPath(&doc, "providers.docker.network", networkName); err != nil {
		return nil, fmt.Errorf("failed to set provider network: %w", err)
	}
	if err := yamlpatch.SetPath(&doc, "providers.docker.endpoint", ops.Engine().TraefikEndpoint()); err != nil {
		return nil, fmt.Errorf("failed to set provider endpoint: %w", err)
	}
	if err := yamlpatch.SetPath(&doc, "certificatesResolvers.letsencrypt.acme.email", email); err != nil {
		return nil, fmt.Errorf("failed to set acme email: %w", err)
	}
	// The binding addresses and log buffer are overwritten from constants so
	// the template literal can never be the source of truth.
	for _, bind := range []struct {
		path string
		val  string
	}{
		{"entryPoints.web.address", constants.BindHTTP},
		{"entryPoints.websecure.address", constants.BindHTTPS},
		{"entryPoints.internal.address", constants.BindInternal},
		{"entryPoints." + constants.EntryPointDashboard + ".address", constants.BindDashboard},
	} {
		if err := yamlpatch.SetPath(&doc, bind.path, bind.val); err != nil {
			return nil, fmt.Errorf("failed to set %s: %w", bind.path, err)
		}
	}
	if err := yamlpatch.SetPath(&doc, "accessLog.bufferingSize", constants.AccessLogBufferSizeDefault); err != nil {
		return nil, fmt.Errorf("failed to set access log buffer: %w", err)
	}
	return yamlpatch.Marshal(&doc)
}

// mergeTraefikConfigs merges existing config with template.
// - Managed sections (providers, certificatesResolvers) are taken from template
// - entryPoints are merged: user additions preserved, web/websecure ensured from template
// - Every other top-level key in either map is preserved (existing wins on conflict).
func mergeTraefikConfigs(existing, template map[string]any) map[string]any {
	result := make(map[string]any, len(existing)+len(template))

	managed := make(map[string]struct{}, len(managedTraefikSections)+1)
	for _, k := range managedTraefikSections {
		managed[k] = struct{}{}
	}
	managed["entryPoints"] = struct{}{}

	// Preserve every non-managed key from the template first (so it acts as a
	// default), then let the existing file override — user edits win.
	for k, v := range template {
		if _, isManaged := managed[k]; isManaged {
			continue
		}
		result[k] = v
	}
	for k, v := range existing {
		if _, isManaged := managed[k]; isManaged {
			continue
		}
		result[k] = v
	}

	// Managed sections - always use template
	for _, section := range managedTraefikSections {
		if val, ok := template[section]; ok {
			result[section] = val
		}
	}

	// entryPoints - merge: preserve user additions, ensure web/websecure from template
	result["entryPoints"] = mergeEntryPoints(existing, template)

	return result
}

// mergeEntryPoints merges entryPoints configs.
// Preserves user-added entrypoints, ensures web/websecure/internal/traefik exist from template.
func mergeEntryPoints(existing, template map[string]any) map[string]any {
	result := make(map[string]any)

	// Start with existing entryPoints (preserves user additions)
	if existingEP, ok := existing["entryPoints"].(map[string]any); ok {
		maps.Copy(result, existingEP)
	}

	// Ensure the srv-managed entrypoints from the template are present.
	if templateEP, ok := template["entryPoints"].(map[string]any); ok {
		for _, name := range []string{"web", "websecure", constants.EntryPointInternal, constants.EntryPointDashboard} {
			if v, ok := templateEP[name]; ok {
				result[name] = v
			}
		}
	}

	return result
}
