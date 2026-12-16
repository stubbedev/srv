package traefik

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stubbedev/srv/internal/config"
	"github.com/stubbedev/srv/internal/constants"
	"github.com/stubbedev/srv/internal/mkcert"
	"github.com/stubbedev/srv/internal/shell/shelltest"
)

func TestWriteDashboardProxyConfig(t *testing.T) {
	cfg := newTraefikCfg(t)
	if err := writeDashboardProxyConfig(cfg); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(cfg.TraefikConfDir(), "proxy-traefik.yml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), constants.TraefikDashboardDomain) {
		t.Error("config missing dashboard domain")
	}
}

func TestRefreshDashboardProxyConfigMovesTheRouteToTheCurrentPort(t *testing.T) {
	cfg := newTraefikCfg(t)
	path := dashboardProxyConfigPath(cfg)
	if err := os.WriteFile(path, []byte("url: http://localhost:8080\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := refreshDashboardProxyConfig(cfg); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), ":"+constants.PortDashboardStr) {
		t.Errorf("route not moved to the dashboard port:\n%s", data)
	}
}

func TestRefreshDashboardProxyConfigLeavesAnInstallWithoutTheRouteAlone(t *testing.T) {
	cfg := newTraefikCfg(t)

	if err := refreshDashboardProxyConfig(cfg); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(dashboardProxyConfigPath(cfg)); !os.IsNotExist(err) {
		t.Errorf("route was created where install had none: %v", err)
	}
}

func TestSetupDashboardProxyHappy(t *testing.T) {
	root := t.TempDir()
	t.Setenv("SRV_ROOT", root)
	config.ResetCache()
	t.Cleanup(config.ResetCache)
	if err := os.MkdirAll(filepath.Join(root, "traefik", "conf"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mkcert.SwapEngine(&stubMkcertEngine{}))
	swapShell(t, shelltest.New(nil))
	if err := SetupDashboardProxy(); err != nil {
		t.Errorf("err: %v", err)
	}
}

func TestCheckPortConflicts(t *testing.T) {
	swapShell(t, shelltest.New(nil))
	_ = CheckPortConflicts() // just exercise it; result depends on host
}
