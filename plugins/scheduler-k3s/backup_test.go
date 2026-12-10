package scheduler_k3s

import (
	"reflect"
	"testing"
)

func TestBackupGlobalProperties(t *testing.T) {
	charts := []HelmChart{
		{ReleaseName: "cert-manager", DefaultEnabled: true},
		{ReleaseName: "longhorn", DefaultEnabled: false},
		{ReleaseName: "keda", DefaultEnabled: false},
		{ReleaseName: "traefik", DefaultEnabled: false},
	}

	cases := []struct {
		name       string
		properties map[string]string
		installed  []string
		want       map[string]string
	}{
		{
			name: "drops pending chart hooks",
			properties: map[string]string{
				"chart-pending-hooks.longhorn": "1.9.0",
				"upgrade-drain":                "true",
			},
			want: map[string]string{
				"upgrade-drain": "true",
			},
		},
		{
			name:       "records an installed optional chart without a property",
			properties: map[string]string{},
			installed:  []string{"longhorn"},
			want: map[string]string{
				"chart-enabled.longhorn": "true",
			},
		},
		{
			name: "keeps an explicit chart-enabled value",
			properties: map[string]string{
				"chart-enabled.longhorn": "false",
			},
			installed: []string{"longhorn"},
			want: map[string]string{
				"chart-enabled.longhorn": "false",
			},
		},
		{
			name:       "skips default-enabled and ingress-class charts",
			properties: map[string]string{},
			installed:  []string{"cert-manager", "traefik"},
			want:       map[string]string{},
		},
		{
			name:       "skips optional charts that are not installed",
			properties: map[string]string{},
			want:       map[string]string{},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			installed := func(chart HelmChart) bool {
				for _, name := range tc.installed {
					if name == chart.ReleaseName {
						return true
					}
				}
				return false
			}

			got := backupGlobalProperties(tc.properties, charts, installed)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("backupGlobalProperties() = %v, want %v", got, tc.want)
			}
		})
	}
}
