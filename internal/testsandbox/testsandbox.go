// Package testsandbox keeps srv's test suite off the developer's machine.
// srv drives sudo, systemd-resolved, trust stores, firewalls and service
// managers, and a test that reaches one of them on a real host prompts for a
// password (sudo, polkit) or changes the system. Every test binary therefore
// calls Require from its TestMain and refuses to run unless the environment
// declares itself a sandbox: the dev container (Dockerfile.dev), the CI
// runners' throwaway VMs, and the Nix build sandbox set EnvVar.
package testsandbox

import (
	"fmt"
	"os"
)

// EnvVar marks a disposable environment the suite may run in.
const EnvVar = "SRV_TEST_SANDBOX"

// Require ends the test binary unless it runs inside a sandbox, explaining
// how to run the suite instead. Call it first thing in TestMain.
func Require() {
	if os.Getenv(EnvVar) == "1" {
		return
	}
	fmt.Fprintf(os.Stderr, "srv tests run only inside the dev container, never on the host "+
		"(they exec sudo, resolvectl, systemctl and trust-store tools).\n"+
		"Run them with `just test` (starts the container when needed), or\n"+
		"`just dev go test ./internal/dnsd/` for a subset. A dev container started\n"+
		"before this rule existed needs `just dev-up` to pick it up. %s=1 marks a sandbox.\n", EnvVar)
	os.Exit(2)
}
