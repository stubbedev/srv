package traefik

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stubbedev/srv/internal/config"
	"github.com/stubbedev/srv/internal/constants"
)

func reconcileCfg(t *testing.T) *config.Config {
	t.Helper()
	t.Setenv("SRV_ROOT", t.TempDir())
	config.ResetCache()
	t.Cleanup(config.ResetCache)
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	return cfg
}

func TestInstalledVersionRoundTrip(t *testing.T) {
	cfg := reconcileCfg(t)
	if v := InstalledVersion(cfg); v != "" {
		t.Errorf("fresh install marker = %q, want empty", v)
	}
	if err := MarkInstalled(cfg, "v1.2.3"); err != nil {
		t.Fatal(err)
	}
	if v := InstalledVersion(cfg); v != "v1.2.3" {
		t.Errorf("marker = %q, want v1.2.3", v)
	}
}

func TestReconcileVersionNoOps(t *testing.T) {
	// dev placeholder → never reconciles (and never touches docker).
	if did, err := ReconcileVersion(constants.DefaultVersion); err != nil || did {
		t.Errorf("dev version: did=%v err=%v, want (false,nil)", did, err)
	}

	// Not installed (no compose file) → no-op.
	cfg := reconcileCfg(t)
	if did, err := ReconcileVersion("v9"); err != nil || did {
		t.Errorf("uninstalled: did=%v err=%v, want (false,nil)", did, err)
	}

	// Installed + marker already matches → no-op (no docker call).
	if err := os.MkdirAll(filepath.Dir(cfg.TraefikComposePath()), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg.TraefikComposePath(), []byte("services: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := MarkInstalled(cfg, "v9"); err != nil {
		t.Fatal(err)
	}
	if did, err := ReconcileVersion("v9"); err != nil || did {
		t.Errorf("marker match: did=%v err=%v, want (false,nil)", did, err)
	}
}

func TestEdgeChangeOf(t *testing.T) {
	same, other := []byte("a"), []byte("b")
	cases := []struct {
		name                        string
		composeBefore, composeAfter []byte
		staticBefore, staticAfter   []byte
		want                        edgeChange
		wantArgs                    []string
	}{
		{"nothing changed", same, same, same, same, edgeUnchanged, nil},
		{"static config only", same, same, same, other, edgeStaticConfig, []string{"restart"}},
		{"compose only", same, other, same, same, edgeComposeDefinition, []string{"up", "-d"}},
		{"both", same, other, same, other, edgeComposeDefinition, []string{"up", "-d"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := edgeChangeOf(c.composeBefore, c.composeAfter, c.staticBefore, c.staticAfter)
			if got != c.want {
				t.Errorf("edgeChangeOf = %v, want %v", got, c.want)
			}
			if args := edgeApplyArgs(got); strings.Join(args, " ") != strings.Join(c.wantArgs, " ") {
				t.Errorf("edgeApplyArgs = %v, want %v", args, c.wantArgs)
			}
		})
	}
}
