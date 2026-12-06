//go:build e2e

package dns_test

import (
	"os"
	"testing"

	"github.com/stubbedev/srv/internal/testsandbox"
)

func TestMain(m *testing.M) {
	testsandbox.Require()
	os.Exit(m.Run())
}
