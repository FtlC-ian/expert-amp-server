package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUpdateCheckMigrationAndPersistence(t *testing.T) {
	for _, tc := range []struct {
		name, document string
		want           bool
	}{
		{"missing", `{}`, true},
		{"disabled", `{"updateCheckEnabled":false}`, false},
		{"enabled", `{"updateCheckEnabled":true}`, true},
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
			if mgr.Get().Settings.UpdateCheckEnabled != tc.want {
				t.Fatalf("loaded settings: %+v", mgr.Get().Settings)
			}
			next := mgr.Get().Settings
			next.UpdateCheckEnabled = !tc.want
			if _, err := mgr.Update(next); err != nil {
				t.Fatal(err)
			}
			reloaded, err := NewManager(path, "")
			if err != nil {
				t.Fatal(err)
			}
			if reloaded.Get().Settings.UpdateCheckEnabled != !tc.want {
				t.Fatalf("reloaded settings: %+v", reloaded.Get().Settings)
			}
		})
	}
}
