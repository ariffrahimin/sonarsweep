package main

import "testing"

func TestDisplayVersion(t *testing.T) {
	tests := []struct {
		name    string
		version string
		want    string
	}{
		{"tag with v prefix", "v2.1.0", "v2.1.0"},
		{"number without prefix", "2.1.0", "v2.1.0"},
		{"pre-release tag", "v2.1.0-rc.1", "v2.1.0-rc.1"},
		{"pre-release without prefix", "2.1.0-rc.1", "v2.1.0-rc.1"},
		{"two-part version", "2.1", "v2.1"},
		{"default build", "dev", "dev"},
		{"pull request ref", "12/merge", "12/merge"},
		{"branch starting with v", "vendor-update", "vendor-update"},
		{"branch starting with a version", "2.1.0/fix", "2.1.0/fix"},
		{"empty", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := displayVersion(tt.version); got != tt.want {
				t.Errorf("displayVersion(%q) = %q, want %q", tt.version, got, tt.want)
			}
		})
	}
}
