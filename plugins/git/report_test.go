package git

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIsValidDeployBranch(t *testing.T) {
	cases := []struct {
		branch string
		want   bool
	}{
		{branch: "master", want: true},
		{branch: "main", want: true},
		{branch: "feature/new-thing", want: true},
		{branch: "release-1.2", want: true},
		{branch: "", want: false},
		{branch: "-x", want: false},
		{branch: "--receive-pack=x", want: false},
		{branch: "a b", want: false},
		{branch: "../x", want: false},
		{branch: "a/../b", want: false},
		{branch: "a..b", want: false},
		{branch: "/x", want: false},
		{branch: "x/", want: false},
		{branch: "x.lock", want: false},
		{branch: "x~1", want: false},
		{branch: "x^", want: false},
		{branch: "x:y", want: false},
		{branch: "@{-1}", want: false},
		{branch: "x\ny", want: false},
	}

	for _, tc := range cases {
		t.Run(tc.branch, func(t *testing.T) {
			if got := isValidDeployBranch(tc.branch); got != tc.want {
				t.Errorf("isValidDeployBranch(%q) = %v, want %v", tc.branch, got, tc.want)
			}
		})
	}
}

func TestReportLastUpdatedAtRequiresValidBranch(t *testing.T) {
	libRoot := t.TempDir()
	dokkuRoot := t.TempDir()
	t.Setenv("DOKKU_LIB_ROOT", libRoot)
	t.Setenv("DOKKU_ROOT", dokkuRoot)

	appName := "test-app"
	headsDir := filepath.Join(dokkuRoot, appName, "refs", "heads")
	if err := os.MkdirAll(headsDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(filepath.Join(headsDir, "master"), []byte("0000000000000000000000000000000000000000\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dokkuRoot, "outside"), []byte("data\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	propertyDir := filepath.Join(libRoot, "config", "git", appName)
	if err := os.MkdirAll(propertyDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	if got := reportLastUpdatedAt(appName); got == "" {
		t.Errorf("reportLastUpdatedAt with the default branch = %q, want a timestamp", got)
	}

	if err := os.WriteFile(filepath.Join(propertyDir, "deploy-branch"), []byte("../../../outside"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	if got := reportLastUpdatedAt(appName); got != "" {
		t.Errorf("reportLastUpdatedAt with an invalid branch = %q, want empty", got)
	}
}
