package scheduler_k3s

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dokku/dokku/plugins/common"
)

// setupIngressClassHost points the property store at an empty directory,
// with the kubeconfig present or missing, and the ingress-class set when given
func setupIngressClassHost(t *testing.T, kubeconfig bool, ingressClass string) {
	t.Helper()
	setupGatewayProperties(t)
	if err := common.PropertySetup("scheduler-k3s"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	path := filepath.Join(t.TempDir(), "kubeconfig")
	if kubeconfig {
		if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	writeGlobalProperty(t, "kubeconfig-path", path)
	if ingressClass != "" {
		writeGlobalProperty(t, "ingress-class", ingressClass)
	}
}

// writeGlobalProperty writes a global scheduler-k3s property
func writeGlobalProperty(t *testing.T, property string, value string) {
	t.Helper()
	if err := common.PropertyWrite("scheduler-k3s", "--global", property, value); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestMigrateDefaultIngressClass(t *testing.T) {
	cases := []struct {
		name         string
		kubeconfig   bool
		ingressClass string
		want         string
	}{
		{name: "existing cluster on the default", kubeconfig: true, want: "nginx"},
		{name: "no cluster", want: ""},
		{name: "explicit class", kubeconfig: true, ingressClass: "traefik", want: "traefik"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupIngressClassHost(t, tc.kubeconfig, tc.ingressClass)
			if err := migrateDefaultIngressClass(); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := getGlobalIngressClass(); got != tc.want {
				t.Errorf("ingress-class = %q, want %q", got, tc.want)
			}
		})
	}

	t.Run("a second run changes nothing", func(t *testing.T) {
		setupIngressClassHost(t, false, "")
		if err := migrateDefaultIngressClass(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if err := os.WriteFile(getComputedKubeconfigPath(), []byte("{}"), 0o600); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if err := migrateDefaultIngressClass(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := getGlobalIngressClass(); got != "" {
			t.Errorf("ingress-class = %q, want it unset", got)
		}
		if got := getComputedIngressClass(); got != "traefik-gateway" {
			t.Errorf("computed ingress-class = %q", got)
		}
	})
}

func TestBackupImportIngressClass(t *testing.T) {
	cases := []struct {
		name       string
		backup     map[string]string
		kubeconfig bool
		current    string
		want       string
	}{
		{name: "no value onto an empty host", backup: map[string]string{"upgrade-drain": "true"}, want: "nginx"},
		{name: "no value onto a host with a class", backup: map[string]string{"upgrade-drain": "true"}, current: "traefik", want: "traefik"},
		{name: "no value onto a host with a cluster", backup: map[string]string{"upgrade-drain": "true"}, kubeconfig: true, want: ""},
		{name: "a value", backup: map[string]string{"ingress-class": "envoy-gateway"}, want: "envoy-gateway"},
		{name: "a backup without scheduler-k3s settings", want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupIngressClassHost(t, tc.kubeconfig, tc.current)
			scopeDir := t.TempDir()
			if err := common.BackupPropertyExportValues("scheduler-k3s", "--global", scopeDir, "", tc.backup); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if err := TriggerBackupGlobalImport(scopeDir); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := getGlobalIngressClass(); got != tc.want {
				t.Errorf("ingress-class = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestBackupExportIngressClass(t *testing.T) {
	cases := []struct {
		name         string
		kubeconfig   bool
		ingressClass string
		want         string
	}{
		{name: "unset without a cluster", want: ""},
		{name: "unset with a cluster", kubeconfig: true, want: "traefik-gateway"},
		{name: "set without a cluster", ingressClass: "nginx", want: "nginx"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupIngressClassHost(t, tc.kubeconfig, tc.ingressClass)
			properties, err := common.PropertyGetAll("scheduler-k3s", "--global")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := backupIngressClass(properties)["ingress-class"]; got != tc.want {
				t.Errorf("exported ingress-class = %q, want %q", got, tc.want)
			}
		})
	}
}
