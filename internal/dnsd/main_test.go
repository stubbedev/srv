package dnsd

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stubbedev/srv/internal/testsandbox"
)

// TestMain points the uplink resolv.conf at a path that does not exist, so
// no test forwards to, or watches, the host's real resolvers. Tests that
// exercise the uplink layer write their own file there.
func TestMain(m *testing.M) {
	testsandbox.Require()
	dir, err := os.MkdirTemp("", "srv-dnsd-test-*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "TestMain: create temp dir: %v\n", err)
		os.Exit(1)
	}
	uplinkResolvConf = filepath.Join(dir, "resolv.conf")
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
