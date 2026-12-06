package resolvconf

import (
	"slices"
	"testing"
)

func TestNameservers(t *testing.T) {
	in := "# nameserver 9.9.9.9\nsearch lan\nnameserver\t10.0.0.1 # router\n  nameserver 1.1.1.1\nnameservers 2.2.2.2\nnameserver fe80::1%2\nnameserver\n"
	got := slices.Collect(Nameservers(in))
	if want := []string{"10.0.0.1", "1.1.1.1", "fe80::1%2"}; !slices.Equal(got, want) {
		t.Errorf("Nameservers = %v, want %v", got, want)
	}
	if first := FirstNameserver(in); first != "10.0.0.1" {
		t.Errorf("FirstNameserver = %q", first)
	}
	if first := FirstNameserver("search lan\n"); first != "" {
		t.Errorf("FirstNameserver(no nameserver) = %q, want empty", first)
	}
}

func TestNameserversAllocatesNothing(t *testing.T) {
	in := "search lan\nnameserver 10.0.0.1\nnameserver 1.1.1.1\n"
	if n := testing.AllocsPerRun(100, func() {
		for range Nameservers(in) {
		}
	}); n != 0 {
		t.Errorf("walking Nameservers allocated %v times", n)
	}
}
