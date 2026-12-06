package traefik

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stubbedev/srv/internal/constants"
	"github.com/stubbedev/srv/internal/shell/shelltest"
)

// withDelegates pins the resolved version to one that reads dns-delegate.d
// and points both routing files at fresh scratch paths.
func withDelegates(t *testing.T) (dropIn, delegate string) {
	t.Helper()
	dir := t.TempDir()
	dropIn = filepath.Join(dir, "resolved.conf.d", "srv-local.conf")
	delegate = filepath.Join(dir, "dns-delegate.d", "srv.dns-delegate")
	oldDropIn, oldDelegate, oldVersion := resolvedConfigPath, resolvedDelegatePath, resolvedVersion
	resolvedConfigPath, resolvedDelegatePath = dropIn, delegate
	resolvedVersion = func() (int, error) { return constants.SystemdResolvedDelegateMinVersion, nil }
	t.Cleanup(func() {
		resolvedConfigPath, resolvedDelegatePath, resolvedVersion = oldDropIn, oldDelegate, oldVersion
	})
	return dropIn, delegate
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func sudoWrites(fake *shelltest.Fake) map[string]string {
	writes := map[string]string{}
	for _, c := range fake.Snapshot() {
		if c.Method == "SudoWrite" {
			writes[c.Args[1]] = c.Stdin
		}
	}
	return writes
}

func countMethod(fake *shelltest.Fake, method string) int {
	n := 0
	for _, c := range fake.Snapshot() {
		if c.Method == method {
			n++
		}
	}
	return n
}

// The golden bytes matter for the same reason as the drop-in's: a byte
// change costs every user one systemd-resolved restart.
func TestRenderResolvedDelegateGolden(t *testing.T) {
	if got, want := renderResolvedDelegate([]string{"~test", "~foo.dev"}), "[Delegate]\nDNS=127.0.0.1:15353\nDomains=~test ~foo.dev\nDefaultRoute=no\n"; got != want {
		t.Errorf("delegate = %q, want %q", got, want)
	}
	if got, want := renderResolvedStubConf(), "[Resolve]\nDNSStubListener=yes\n"; got != want {
		t.Errorf("stub drop-in = %q, want %q", got, want)
	}
}

// On a resolved with delegates srv's server must not be a global server:
// the routing goes into the delegate and the drop-in keeps only the stub
// listener, so lookups srv does not own never touch srv.
func TestUpdateSystemdResolvedConfigWritesDelegate(t *testing.T) {
	dropIn, delegate := withDelegates(t)
	fake := shelltest.New(nil)
	swapShell(t, fake)
	if err := updateSystemdResolvedConfig([]string{"foo.dev", "app.test"}); err != nil {
		t.Fatal(err)
	}
	writes := sudoWrites(fake)
	if got := writes[delegate]; got != renderResolvedDelegate([]string{"~test", "~localhost", "~foo.dev"}) {
		t.Errorf("delegate = %q", got)
	}
	if got := writes[dropIn]; strings.Contains(got, "DNS=") || got != renderResolvedStubConf() {
		t.Errorf("drop-in = %q, want only the stub listener", got)
	}
	if n := countMethod(fake, "SudoSystemctl"); n != 1 {
		t.Errorf("resolved restarted %d times, want once", n)
	}
}

func TestUpdateSystemdResolvedConfigDelegateIdempotent(t *testing.T) {
	dropIn, delegate := withDelegates(t)
	writeFile(t, dropIn, renderResolvedStubConf())
	writeFile(t, delegate, renderResolvedDelegate([]string{"~test", "~localhost", "~foo.dev"}))
	fake := shelltest.New(nil)
	swapShell(t, fake)
	if err := updateSystemdResolvedConfig([]string{"foo.dev"}); err != nil {
		t.Fatal(err)
	}
	for _, c := range fake.Snapshot() {
		if c.Name == "sudo" {
			t.Errorf("unchanged routing must not touch the system, got %s %v", c.Method, c.Args)
		}
	}
	if err := checkResolvedRouting(mustPlan(t, []string{"foo.dev"})); err != nil {
		t.Errorf("up-to-date routing reported a problem: %v", err)
	}
}

// An upgrade from a global DNS= drop-in rewrites it to the stub-only form.
func TestUpdateSystemdResolvedConfigMigratesGlobalServerToDelegate(t *testing.T) {
	dropIn, delegate := withDelegates(t)
	writeFile(t, dropIn, renderResolvedConf([]string{"~test", "~localhost"}))
	if err := checkResolvedRouting(mustPlan(t, nil)); err == nil {
		t.Error("a global DNS= drop-in on a delegate-capable resolved must be reported")
	}
	fake := shelltest.New(nil)
	swapShell(t, fake)
	if err := updateSystemdResolvedConfig(nil); err != nil {
		t.Fatal(err)
	}
	writes := sudoWrites(fake)
	if writes[dropIn] != renderResolvedStubConf() {
		t.Errorf("drop-in not migrated: %q", writes[dropIn])
	}
	if _, ok := writes[delegate]; !ok {
		t.Error("delegate not written")
	}
}

// Without delegate support a leftover delegate is removed rather than left
// to route alongside the global server.
func TestUpdateSystemdResolvedConfigLegacyRemovesDelegate(t *testing.T) {
	_, delegate := withDelegates(t)
	resolvedVersion = func() (int, error) { return constants.SystemdResolvedDelegateMinVersion - 1, nil }
	writeFile(t, delegate, renderResolvedDelegate([]string{"~test"}))
	fake := shelltest.New(nil)
	swapShell(t, fake)
	if err := updateSystemdResolvedConfig(nil); err != nil {
		t.Fatal(err)
	}
	removed := false
	for _, c := range fake.Snapshot() {
		if c.Method == "SudoRemove" && c.Args[len(c.Args)-1] == delegate {
			removed = true
		}
	}
	if !removed {
		t.Error("stale delegate was not removed")
	}
}

func TestUpdateSystemdResolvedConfigVersionErr(t *testing.T) {
	withDelegates(t)
	resolvedVersion = func() (int, error) { return 0, errors.New("no resolvectl") }
	swapShell(t, shelltest.New(nil))
	if err := updateSystemdResolvedConfig(nil); err == nil || !strings.Contains(err.Error(), "no resolvectl") {
		t.Errorf("version detection failure must surface, got %v", err)
	}
}

func linkManaged(t *testing.T, path, content string) {
	t.Helper()
	source := filepath.Join(t.TempDir(), "generated")
	writeFile(t, source, content)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(source, path); err != nil {
		t.Fatal(err)
	}
}

// A NixOS-managed drop-in that still registers srv globally is the setup
// that sent every host lookup through srv: report it with the files to
// generate instead, and touch nothing.
func TestManagedGlobalServerReportedOnDelegateResolved(t *testing.T) {
	dropIn, delegate := withDelegates(t)
	linkManaged(t, dropIn, "[Resolve]\nDNS=127.0.0.1:15353\nDomains=~test ~localhost ~foo.dev\nDNSStubListener=yes\n")
	fake := shelltest.New(nil)
	swapShell(t, fake)
	err := updateSystemdResolvedConfig([]string{"foo.dev"})
	if _, ok := errors.AsType[*ManagedResolvedRoutingError](err); !ok {
		t.Fatalf("err = %v, want a ManagedResolvedRoutingError", err)
	}
	msg := err.Error()
	for _, want := range []string{delegate + " is missing", "global resolved server", "[Delegate]", "DefaultRoute=no", "Domains=~test ~localhost ~foo.dev"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error lacks %q:\n%s", want, msg)
		}
	}
	assertNoSudo(t, fake)
}

func TestManagedDelegateRoutingAccepted(t *testing.T) {
	dropIn, delegate := withDelegates(t)
	linkManaged(t, dropIn, "[Resolve]\nDNSStubListener=yes\n")
	linkManaged(t, delegate, "[Delegate]\nDNS=127.0.0.1:15353\nDomains=~test ~localhost ~foo.dev ~extra.dev\nDefaultRoute=no\n")
	fake := shelltest.New(nil)
	swapShell(t, fake)
	if err := updateSystemdResolvedConfig([]string{"foo.dev"}); err != nil {
		t.Fatalf("a managed delegate routing every domain is not an error: %v", err)
	}
	assertNoSudo(t, fake)
}

func TestParseSystemdVersion(t *testing.T) {
	for banner, want := range map[string]int{
		"systemd 262 (262.2)\n+PAM +AUDIT": 262,
		"systemd 255 (255.4-1ubuntu8)":     255,
	} {
		if got, err := parseSystemdVersion(banner); err != nil || got != want {
			t.Errorf("parseSystemdVersion(%q) = %d, %v; want %d", banner, got, err, want)
		}
	}
	for _, bad := range []string{"", "resolvectl 1", "systemd x"} {
		if _, err := parseSystemdVersion(bad); err == nil {
			t.Errorf("parseSystemdVersion(%q) succeeded", bad)
		}
	}
}

func mustPlan(t *testing.T, domains []string) resolvedRoutingPlan {
	t.Helper()
	plan, err := planResolvedRouting(domains)
	if err != nil {
		t.Fatal(err)
	}
	return plan
}
