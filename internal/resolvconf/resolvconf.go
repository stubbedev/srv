// Package resolvconf reads resolv.conf-format contents. It is shared by the
// embedded DNS server, which forwards to the host's uplink resolvers, and by
// the resolver setup code, which inspects where /etc/resolv.conf sends
// lookups.
package resolvconf

import (
	"iter"
	"strings"
)

// Nameservers yields every `nameserver` address in resolv.conf contents, in
// file order. It slices the input rather than splitting fields, so walking a
// file allocates nothing.
func Nameservers(contents string) iter.Seq[string] {
	return func(yield func(string) bool) {
		for line := range strings.SplitSeq(contents, "\n") {
			rest, ok := strings.CutPrefix(strings.TrimSpace(line), "nameserver")
			if !ok || rest == "" || (rest[0] != ' ' && rest[0] != '\t') {
				continue
			}
			addr := strings.TrimSpace(rest)
			if i := strings.IndexAny(addr, " \t"); i >= 0 {
				addr = addr[:i]
			}
			if addr != "" && !yield(addr) {
				return
			}
		}
	}
}

// FirstNameserver returns the nameserver resolv.conf contents send lookups
// to first, or "" when none is listed.
func FirstNameserver(contents string) string {
	for addr := range Nameservers(contents) {
		return addr
	}
	return ""
}
