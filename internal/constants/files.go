package constants

import "os"

// =============================================================================
// File Permissions
// =============================================================================

// File and directory permission constants.
const (
	// FilePermDefault is the default permission for regular files (rw-r--r--).
	FilePermDefault os.FileMode = 0o644
	// FilePermACME is the permission for ACME certificate files (rw-------).
	FilePermACME os.FileMode = 0o600
	// DirPermDefault is the default permission for directories (rwxr-xr-x).
	DirPermDefault os.FileMode = 0o755
	// DirPermPrivate is the permission for directories holding secrets such as
	// private keys (rwx------).
	DirPermPrivate os.FileMode = 0o700
)

// =============================================================================
// File Names and Extensions
// =============================================================================

const (
	// DockerComposeFile is the standard docker-compose filename.
	DockerComposeFile = "docker-compose.yml"
	// TraefikStaticConfigFile is Traefik's static configuration filename.
	TraefikStaticConfigFile = "traefik.yml"
	// MetadataFile is the filename for site metadata.
	MetadataFile = "metadata.yml"
	// MetadataSchemaURL is the JSON Schema URL stamped into generated metadata.yml
	// files so editors (yaml-language-server) provide completion + validation.
	MetadataSchemaURL = "https://raw.githubusercontent.com/stubbedev/srv/master/schemas/metadata.schema.json"
	// UserConfigSchemaURL is the JSON Schema URL stamped into generated config.yml files.
	UserConfigSchemaURL = "https://raw.githubusercontent.com/stubbedev/srv/master/schemas/config.schema.json"
	// ProxyMetadataSchemaURL is the JSON Schema URL stamped into generated proxy metadata.yml files.
	ProxyMetadataSchemaURL = "https://raw.githubusercontent.com/stubbedev/srv/master/schemas/proxy-metadata.schema.json"
	// RedirectDNSSchemaURL is the JSON Schema URL stamped into DNS-only redirect-*.yml files.
	// HTTP redirect files are Traefik dynamic config and are not covered by a srv schema.
	RedirectDNSSchemaURL = "https://raw.githubusercontent.com/stubbedev/srv/master/schemas/redirect-dns.schema.json"
	// NginxConfFile is the nginx configuration filename.
	NginxConfFile = "nginx.conf"
	// UserConfigFile is the user configuration filename.
	UserConfigFile = "config.yml"
	// EnvTraefikFile is the Traefik environment file.
	EnvTraefikFile = "env.traefik"
	// LocalDomainsFile is the local domains registry file.
	LocalDomainsFile = "local-domains.txt"
	PeersFile        = "peers.json"
	// RootCAFile is the mkcert root CA filename.
	RootCAFile = "rootCA.pem"
	// ACMEJSONFile is the ACME certificate storage file.
	ACMEJSONFile = "acme.json"
	// DnsmasqConfFile is the dnsmasq configuration file.
	DnsmasqConfFile = "dnsmasq.conf"
	// DnsmasqHostsDir is the directory dnsmasq watches (via the hostsdir=
	// directive) for auto-reloaded exact host records. dnsmasq picks up
	// changes to files in it without a restart or a SIGHUP.
	DnsmasqHostsDir = "dnsmasq.hosts"
	// DnsmasqHostsFile is the srv-managed file inside DnsmasqHostsDir holding
	// one /etc/hosts-format line per registered non-wildcard local domain.
	DnsmasqHostsFile = "srv-domains"
)

// File extensions.
const (
	// ExtCert is the certificate file extension.
	ExtCert = ".crt"
	// ExtKey is the key file extension.
	ExtKey = ".key"
	// ExtYAML is the YAML file extension.
	ExtYAML = ".yml"
	// ExtTmp is the temporary file extension.
	ExtTmp = ".tmp"
)

// =============================================================================
// Directory Names
// =============================================================================

const (
	// TraefikSubdir is the traefik subdirectory name.
	TraefikSubdir = "traefik"
	// SitesSubdir is the sites subdirectory name.
	SitesSubdir = "sites"
	// ProxiesSubdir is the proxies subdirectory name (proxy metadata sidecars).
	ProxiesSubdir = "proxies"
	// CertsSubdir is the certificates subdirectory name.
	CertsSubdir = "certs"
	// LogsSubdir is the logs subdirectory name.
	LogsSubdir = "logs"
	// ConfSubdir is the configuration subdirectory name.
	ConfSubdir = "conf"
	// DefaultConfigDir is the default config directory under home.
	DefaultConfigDir = ".config"
)

// =============================================================================
// Environment Variables
// =============================================================================

const (
	// EnvSrvRoot is the environment variable for the srv root directory.
	EnvSrvRoot = "SRV_ROOT"
	// EnvXDGConfigHome is the XDG config home environment variable.
	EnvXDGConfigHome = "XDG_CONFIG_HOME"
	// EnvACMEEmail is the environment variable prefix for ACME email.
	EnvACMEEmail = "ACME_EMAIL"
	// EnvMCPHTTPAddr overrides the listen address for `srv mcp --http`.
	EnvMCPHTTPAddr = "SRV_MCP_HTTP_ADDR"
	// EnvMCPHTTPPath overrides the endpoint path for `srv mcp --http`.
	EnvMCPHTTPPath = "SRV_MCP_HTTP_PATH"
	// EnvContainerEngine overrides the container_engine config key. Set by the
	// e2e harness so one checkout can be driven against several engines.
	EnvContainerEngine = "SRV_CONTAINER_ENGINE"
	// EnvDockerHost is the socket every Docker-compatible API client reads. srv
	// exports it from the resolved engine so the SDK client and Compose v2 both
	// talk to the same daemon.
	EnvDockerHost = "DOCKER_HOST"
	// EnvXDGRuntimeDir is where a rootless engine puts its per-user socket.
	EnvXDGRuntimeDir = "XDG_RUNTIME_DIR"
)

// =============================================================================
// MCP HTTP Transport
// =============================================================================

const (
	// DefaultMCPHTTPAddr is the default listen address for the MCP HTTP
	// transport. Loopback only: the endpoint mutates a privileged Traefik edge,
	// so it trusts local processes and is not exposed off-host by default.
	DefaultMCPHTTPAddr = "127.0.0.1:8765"
	// DefaultMCPHTTPPath is the default endpoint path for the MCP HTTP transport.
	DefaultMCPHTTPPath = "/mcp"
)

// =============================================================================
// System Paths
// =============================================================================

const (
	// SystemdResolvePath is the resolv.conf systemd-resolved writes for its
	// stub listener (nameserver 127.0.0.53). It exists whenever resolved runs,
	// whether or not /etc/resolv.conf points at it.
	SystemdResolvePath = "/run/systemd/resolve/stub-resolv.conf"
	// SystemdResolvedUplinkPath is the resolv.conf systemd-resolved writes
	// listing the upstream servers themselves. Pointing /etc/resolv.conf at it
	// ("uplink" mode) sends lookups straight upstream, past resolved's routing.
	SystemdResolvedUplinkPath = "/run/systemd/resolve/resolv.conf"
	// SystemdResolvedStubIP is resolved's stub listener address.
	SystemdResolvedStubIP = "127.0.0.53"
	// ResolvConfPath is the system resolver configuration.
	ResolvConfPath = "/etc/resolv.conf"
	// NsswitchPath is glibc's name-service switch configuration.
	NsswitchPath = "/etc/nsswitch.conf"
	// NixOSMarkerPath exists on NixOS, where /etc is generated declaratively.
	NixOSMarkerPath = "/etc/NIXOS"
	// HomeDirPrefix is the home directory prefix.
	HomeDirPrefix = "~/"
)

// =============================================================================
// DNS Configuration Paths
// =============================================================================

const (
	// SystemdResolvedConfigPath is the systemd-resolved config file path for srv.
	SystemdResolvedConfigPath = "/etc/systemd/resolved.conf.d/srv-local.conf"
	// LegacySystemdResolvedConfigPath is the drop-in name older srv versions
	// wrote. Drop-ins apply in lexicographic order and this name sorts after
	// SystemdResolvedConfigPath, so a leftover file overrides the current one
	// and must be removed on setup.
	LegacySystemdResolvedConfigPath = "/etc/systemd/resolved.conf.d/srv.conf"
	// SystemdResolvedDelegatePath is srv's systemd-resolved DNS delegate:
	// it routes srv's domains to srv's DNS server without making that
	// server a candidate for every other lookup, as a global DNS= does.
	SystemdResolvedDelegatePath = "/etc/systemd/dns-delegate.d/srv.dns-delegate"
	// SystemdResolvedDelegateMinVersion is the first systemd release whose
	// resolved reads dns-delegate.d (systemd.dns-delegate(5)).
	SystemdResolvedDelegateMinVersion = 258
	// NetworkManagerConfigPath is the NetworkManager dnsmasq config file path for srv.
	NetworkManagerConfigPath = "/etc/NetworkManager/dnsmasq.d/srv-local.conf"
	// LegacyNetworkManagerConfigPath is the NetworkManager dnsmasq config name
	// older srv versions wrote; dnsmasq accumulates server= lines across all
	// conf.d files, so a stale file keeps an old routing alive.
	LegacyNetworkManagerConfigPath = "/etc/NetworkManager/dnsmasq.d/srv.conf"
	// MacOSResolverDir is the macOS resolver directory.
	MacOSResolverDir = "/etc/resolver"
)

// =============================================================================
// Traefik Container Paths
// =============================================================================

const (
	// TraefikContainerSitesPath is the mount point for sites inside the Traefik container.
	TraefikContainerSitesPath = "/etc/traefik/sites"
	// TraefikContainerCertsSubdir is the certs subdirectory name inside sites.
	TraefikContainerCertsSubdir = "certs"
)
