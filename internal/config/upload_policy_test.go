package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMenuReportUploadPolicyMigrationAndPersistence(t *testing.T) {
	for _, tc := range []struct {
		name, document string
		want           bool
	}{
		{"legacy missing", `{}`, true},
		{"explicit opt out", `{"menuReportUploadsEnabled":false}`, false},
		{"explicit allow", `{"menuReportUploadsEnabled":true}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(path, []byte(tc.document), 0600); err != nil {
				t.Fatal(err)
			}
			mgr, err := NewManager(path, "")
			if err != nil {
				t.Fatal(err)
			}
			if got := mgr.Get().Settings.MenuReportUploadsEnabled; got != tc.want {
				t.Fatalf("loaded %v, want %v", got, tc.want)
			}
			next := mgr.Get().Settings
			next.MenuReportUploadsEnabled = !tc.want
			if _, err := mgr.Update(next); err != nil {
				t.Fatal(err)
			}
			reloaded, err := NewManager(path, "")
			if err != nil {
				t.Fatal(err)
			}
			if got := reloaded.Get().Settings.MenuReportUploadsEnabled; got != !tc.want {
				t.Fatalf("reloaded %v, want %v", got, !tc.want)
			}
		})
	}
}
