package constants

// =============================================================================
// Traefik Constants
// =============================================================================

const (
	// EntryPointWeb is the Traefik HTTP entrypoint name.
	EntryPointWeb = "web"
	// EntryPointWebsecure is the Traefik HTTPS entrypoint name.
	EntryPointWebsecure = "websecure"
	// EntryPointInternal is the plain-HTTP entrypoint used for in-cluster /
	// host-internal traffic that bypasses TLS.
	EntryPointInternal = "internal"
	// EntryPointDashboard is the entrypoint Traefik serves its insecure API,
	// dashboard and metrics on; Traefik reserves the name.
	EntryPointDashboard = "traefik"
	// ListenerInternal is the metadata.yml `listeners` entry that maps to the
	// internal entrypoint.
	ListenerInternal = "internal"
	// CertResolverLetsEncrypt is the Let's Encrypt certificate resolver name.
	CertResolverLetsEncrypt = "letsencrypt"
	// SiteConfigPrefix is the prefix for site configuration files.
	SiteConfigPrefix = "site-"
	// ProxyConfigPrefix is the prefix for proxy configuration files.
	ProxyConfigPrefix = "proxy-"
	// RedirectConfigPrefix is the prefix for redirect configuration files.
	RedirectConfigPrefix = "redirect-"
	// RoutesConfigPrefix is the prefix for per-site extra route configuration files.
	RoutesConfigPrefix = "routes-"
	// ComposeProjectName is the LEGACY shared compose project that grouped every
	// srv stack (each site + the metrics stack) under one umbrella. That sharing
	// was a bug: `compose up/down` on one stack treats the others as orphans.
	// Each stack now uses its own project (ComposeProjectFor / MetricsComposeProject);
	// this constant remains only for the one-time migration that clears
	// containers still labelled with the old shared project.
	ComposeProjectName = "srv"
	// MetricsComposeProject is the dedicated compose project for the metrics stack.
	MetricsComposeProject = "srv-metrics"
	// LabelSrvSite is the Docker label attached to every srv-managed container.
	LabelSrvSite = "dev.srv.site"
	// LabelSrvType is the Docker label identifying the site type.
	LabelSrvType = "dev.srv.type"
	// TraefikDashboardDomain is the local domain used to expose the Traefik dashboard over HTTPS.
	TraefikDashboardDomain = "traefik.local"
	// TraefikDashboardProxyName is the proxy name used for the dashboard proxy.
	TraefikDashboardProxyName = "traefik"
	// NetworkSuffix is the suffix for the Docker network name.
	NetworkSuffix = "_traefik"
	// NetworkHashLength is the length of the hash in the network name.
	NetworkHashLength = 12
)

// Traefik binding addresses.
const (
	// BindHTTP is the HTTP binding address.
	BindHTTP = ":80"
	// BindHTTPS is the HTTPS binding address.
	BindHTTPS = ":443"
	// BindInternal is the binding address for the plain-HTTP internal entrypoint.
	BindInternal = ":88"
	// BindDashboard is the binding address for the dashboard entrypoint.
	BindDashboard = ":" + PortDashboardStr
)

// Traefik port mappings for docker-compose.
const (
	// PortMapHTTP is the HTTP port mapping.
	PortMapHTTP = "80:80"
	// PortMapHTTPS is the HTTPS port mapping.
	PortMapHTTPS = "443:443"
	// PortMapDashboard is the dashboard port mapping.
	PortMapDashboard = PortDashboardStr + ":" + PortDashboardStr
	// PortMapInternal is the plain-HTTP internal entrypoint mapping.
	PortMapInternal = "88:88"
	// AccessLogBufferSizeDefault is the access-log buffer size rendered into
	// traefik.yml (the template's literal is overwritten from here at render
	// time so there is one source of truth).
	AccessLogBufferSizeDefault = 100
)

// Synthetic cert-site naming.
const (
	// ProxyCertSitePrefix prefixes the synthetic site name a proxy's local
	// cert is stored under.
	ProxyCertSitePrefix = "_proxy-"
)

// Proxy defaults.
const (
	// FallbackTimeoutDefault is the connect timeout to the primary upstream
	// before the native Traefik failover takes over.
	FallbackTimeoutDefault = "2s"
)

// =============================================================================
// Certificate Constants
// =============================================================================

const (
	// CertExpiryWarningDays is the number of days before expiry to show warnings.
	CertExpiryWarningDays = 30
	// HoursPerDay is the number of hours in a day.
	HoursPerDay = 24
)

// =============================================================================
// SSL Types
// =============================================================================

const (
	// TypeLabelLocal is the label for local SSL.
	TypeLabelLocal = "local"
	// TypeLabelProduction is the label for production SSL.
	TypeLabelProduction = "production"
)

// =============================================================================
// DNS Constants
// =============================================================================

const (
	// GoogleDNS1 is the primary Google public DNS server.
	GoogleDNS1 = "8.8.8.8"
	// GoogleDNS2 is the secondary Google public DNS server.
	GoogleDNS2 = "8.8.4.4"
	// DNSTestDomain is the domain used for testing DNS resolution.
	DNSTestDomain = "test.test"
)

// =============================================================================
// Mkcert Constants
// =============================================================================

const (
	// MkcertInstallMac is the macOS mkcert installation command.
	MkcertInstallMac = "brew install mkcert"
	// MkcertInstallURL is the mkcert installation documentation URL.
	MkcertInstallURL = "https://github.com/FiloSottile/mkcert#installation"
)

// =============================================================================
// Firewall Constants
// =============================================================================

const (
	// UFWActiveStatus is the string indicating UFW is active.
	UFWActiveStatus = "Status: active"
	// FirewalldRunning is the string indicating firewalld is running.
	FirewalldRunning = "running"
)
