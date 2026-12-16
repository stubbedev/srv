package constants

// =============================================================================
// Network Constants
// =============================================================================

const (
	// LocalhostIP is the localhost IP address.
	LocalhostIP    = "127.0.0.1"
	LocalhostAlias = "localhost"
	// DockerHostInternal is the hostname for reaching the host from inside a Docker container.
	DockerHostInternal = "host.docker.internal"
)

// =============================================================================
// Port Constants
// =============================================================================

const (
	// PortHTTP is the standard HTTP port.
	PortHTTP = 80
	// PortHTTPS is the standard HTTPS port.
	PortHTTPS = 443
	// PortDashboard is the port of Traefik's insecure API, dashboard and
	// metrics. On Linux Traefik runs in host-network mode, so this port is
	// taken from every other service on the machine; like PortDNS it is high
	// and unassigned so no app's own dev server collides with it.
	PortDashboard = 15390
	// PortInternal is the plain-HTTP "internal" entrypoint port. Used by sites
	// that opt into the internal listener (typically for container→host calls
	// that skip TLS verification).
	PortInternal = 88
	// PortDNS is the port of srv's embedded DNS server. It is deliberately
	// unprivileged: the daemon runs as a user service (systemd user unit,
	// launchd agent), which cannot bind 53 without a sysctl or capability.
	// The system resolver is pointed at 127.0.0.1:<PortDNS> explicitly
	// (systemd-resolved DNS=, NetworkManager server=, macOS resolver port),
	// so neither the well-known port 53 nor mDNS's 5353 is required. 15353
	// is high, unassigned, and keeps the DNS association readable.
	PortDNS = 15353
	// PortStatic is the port of srv's daemon-hosted static file server. Like
	// PortDNS it is deliberately unprivileged (user service) and high +
	// unassigned so the association stays readable. Daemon-served static sites
	// ("srv add --daemon") route to it: Traefik terminates TLS and forwards to
	// this loopback listener, which multiplexes the sites by Host header.
	PortStatic = 15380
	PortPeer   = 15354
	// PortMin is the minimum valid port number.
	PortMin = 1
	// PortMax is the maximum valid port number.
	PortMax = 65535
)

// Port string constants for use in string contexts.
const (
	PortHTTPStr      = "80"
	PortHTTPSStr     = "443"
	PortDashboardStr = "15390"
	PortInternalStr  = "88"
	PortDNSStr       = "15353"
	PortStaticStr    = "15380"
	PortPeerStr      = "15354"
)

// Port name constants for display purposes.
const (
	PortNameHTTP      = "HTTP"
	PortNameHTTPS     = "HTTPS"
	PortNameInternal  = "Internal"
	PortNameDashboard = "Dashboard"
	PortNameDNS       = "DNS"
	PortNameStatic    = "Static HTTP"
	PortNamePeer      = "Peer discovery"
)

// =============================================================================
// Scheme Strings
// =============================================================================

const (
	// SchemeHTTP is the HTTP URL scheme.
	SchemeHTTP = "http"
	// SchemeHTTPS is the HTTPS URL scheme.
	SchemeHTTPS = "https"
	// SchemeHTTPPrefix is the HTTP URL scheme prefix.
	SchemeHTTPPrefix = "http://"
)

// =============================================================================
// Validation Constants
// =============================================================================

const (
	// MaxDomainLength is the maximum length of a domain name.
	MaxDomainLength = 253
	// MaxDomainLabelLength is the maximum length of a domain label.
	MaxDomainLabelLength = 63
	// MaxSiteNameLength is the maximum length of a site name.
	MaxSiteNameLength = 63
)
