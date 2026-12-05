package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestLoadConfig_FileNotFound(t *testing.T) {
	// Save original configPath and restore after test
	originalConfigPath := configPath
	configPath = "nonexistent_config_file_12345.json"
	defer func() { configPath = originalConfigPath }()

	cfg := loadConfig()

	if cfg.SonarURL != "" {
		t.Errorf("Expected empty SonarURL for non-existent file, got %s", cfg.SonarURL)
	}
	if len(cfg.Projects) != 0 {
		t.Errorf("Expected empty Projects for non-existent file, got %d", len(cfg.Projects))
	}
	if len(cfg.SoftwareQualities) != 3 {
		t.Errorf("Expected 3 default SoftwareQualities, got %d", len(cfg.SoftwareQualities))
	}
}

func TestLoadConfig_ValidFile(t *testing.T) {
	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, "sonarsweep.json")

	testConfig := Config{
		SonarURL:          "http://test.example.com:9000",
		Projects:          []string{"test-project-1", "test-project-2"},
		SoftwareQualities: []string{"RELIABILITY", "SECURITY"},
	}

	data, _ := json.Marshal(testConfig)
	os.WriteFile(tmpFile, data, 0644)

	originalConfigPath := configPath
	configPath = tmpFile
	defer func() { configPath = originalConfigPath }()

	cfg := loadConfig()

	if cfg.SonarURL != testConfig.SonarURL {
		t.Errorf("Expected SonarURL %s, got %s", testConfig.SonarURL, cfg.SonarURL)
	}
	if len(cfg.Projects) != len(testConfig.Projects) {
		t.Errorf("Expected %d projects, got %d", len(testConfig.Projects), len(cfg.Projects))
	}
	if cfg.Projects[0] != "test-project-1" || cfg.Projects[1] != "test-project-2" {
		t.Errorf("Projects not parsed correctly, got %v", cfg.Projects)
	}
}

func TestLoadConfig_InvalidJSON(t *testing.T) {
	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, "sonarsweep.json")

	os.WriteFile(tmpFile, []byte("this is not valid json{"), 0644)

	originalConfigPath := configPath
	configPath = tmpFile
	defer func() { configPath = originalConfigPath }()

	cfg := loadConfig()

	if cfg.SonarURL != "" || len(cfg.Projects) != 0 {
		t.Errorf("Expected default config for invalid JSON, got %+v", cfg)
	}
}

func TestSaveConfig_AndLoadConfig_RoundTrip(t *testing.T) {
	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, "sonarsweep.json")

	originalConfigPath := configPath
	configPath = tmpFile
	defer func() { configPath = originalConfigPath }()

	original := Config{
		SonarURL:          "http://roundtrip.test:9000",
		Projects:          []string{"project-a", "project-b", "project-c"},
		SoftwareQualities: []string{"MAINTAINABILITY"},
	}

	_ = saveConfig(original)

	loaded := loadConfig()

	if loaded.SonarURL != original.SonarURL {
		t.Errorf("SonarURL mismatch after round-trip: got %s, want %s", loaded.SonarURL, original.SonarURL)
	}
	if len(loaded.Projects) != len(original.Projects) {
		t.Errorf("Projects count mismatch after round-trip: got %d, want %d", len(loaded.Projects), len(original.Projects))
	}
	if loaded.Projects[0] != "project-a" || loaded.Projects[2] != "project-c" {
		t.Errorf("Projects content mismatch after round-trip: got %v", loaded.Projects)
	}
	if loaded.SoftwareQualities[0] != "MAINTAINABILITY" {
		t.Errorf("SoftwareQualities mismatch after round-trip: got %v", loaded.SoftwareQualities)
	}
}

func TestSaveConfig_CreatesFile(t *testing.T) {
	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, "new_config.json")

	originalConfigPath := configPath
	configPath = tmpFile
	defer func() { configPath = originalConfigPath }()

	cfg := Config{
		SonarURL:          "http://createtest.com:9000",
		Projects:          []string{"auto-created-project"},
		SoftwareQualities: []string{"RELIABILITY", "SECURITY", "MAINTAINABILITY"},
	}

	_ = saveConfig(cfg)

	if _, err := os.Stat(tmpFile); os.IsNotExist(err) {
		t.Errorf("Expected config file to be created at %s", tmpFile)
	}
}

func TestDefaultConfig_HasCorrectSoftwareQualities(t *testing.T) {
	if len(defaultConfig.SoftwareQualities) != 3 {
		t.Errorf("Expected 3 default software qualities, got %d", len(defaultConfig.SoftwareQualities))
	}

	expected := []string{"RELIABILITY", "SECURITY", "MAINTAINABILITY"}
	for i, sq := range expected {
		if defaultConfig.SoftwareQualities[i] != sq {
			t.Errorf("Expected SoftwareQuality[%d] to be %s, got %s", i, sq, defaultConfig.SoftwareQualities[i])
		}
	}
}

func TestLoadConfig_StripsTrailingSlash(t *testing.T) {
	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, "sonarsweep.json")
	configPath = tmpFile
	defer func() { configPath = "" }()

	jsonContent := `{
		"sonarqube_url": "http://example.com:9000/"
	}`
	if err := os.WriteFile(tmpFile, []byte(jsonContent), 0600); err != nil {
		t.Fatalf("Failed to write config file: %v", err)
	}

	cfg := loadConfig()

	if cfg.SonarURL != "http://example.com:9000" {
		t.Errorf("Expected trailing slash to be stripped, got %s", cfg.SonarURL)
	}
}

func TestDefaultConfig_HasCorrectSeverities(t *testing.T) {
	if len(defaultConfig.Severities) != 4 {
		t.Errorf("Expected 4 default severities, got %d", len(defaultConfig.Severities))
	}

	expected := []string{"BLOCKER", "HIGH", "MEDIUM", "LOW"}
	for i, s := range expected {
		if defaultConfig.Severities[i] != s {
			t.Errorf("Expected Severity[%d] to be %s, got %s", i, s, defaultConfig.Severities[i])
		}
	}
}

func TestLoadConfig_ValidSeverities(t *testing.T) {
	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, "sonarsweep.json")

	testConfig := Config{
		SonarURL:          "http://test.com:9000",
		Projects:          []string{"test-project"},
		SoftwareQualities: []string{"RELIABILITY"},
		Severities:        []string{"HIGH", "LOW"},
	}

	data, _ := json.Marshal(testConfig)
	os.WriteFile(tmpFile, data, 0644)

	originalConfigPath := configPath
	configPath = tmpFile
	defer func() { configPath = originalConfigPath }()

	cfg := loadConfig()

	if len(cfg.Severities) != 2 {
		t.Errorf("Expected 2 severities, got %d", len(cfg.Severities))
	}
	if cfg.Severities[0] != "HIGH" || cfg.Severities[1] != "LOW" {
		t.Errorf("Expected severities [HIGH, LOW], got %v", cfg.Severities)
	}
}

func TestLoadConfig_InvalidSeverities_FallsBackToDefault(t *testing.T) {
	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, "sonarsweep.json")

	jsonContent := `{
		"sonarqube_url": "http://test.com:9000",
		"severities": ["INVALID", "BAD"]
	}`
	os.WriteFile(tmpFile, []byte(jsonContent), 0644)

	originalConfigPath := configPath
	configPath = tmpFile
	defer func() { configPath = originalConfigPath }()

	cfg := loadConfig()

	if len(cfg.Severities) != 4 {
		t.Errorf("Expected fallback to 4 default severities, got %d", len(cfg.Severities))
	}
}

func TestLoadConfig_DuplicateSeverities_Removed(t *testing.T) {
	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, "sonarsweep.json")

	jsonContent := `{
		"sonarqube_url": "http://test.com:9000",
		"severities": ["LOW", "HIGH", "LOW", "MEDIUM", "HIGH"]
	}`
	os.WriteFile(tmpFile, []byte(jsonContent), 0644)

	originalConfigPath := configPath
	configPath = tmpFile
	defer func() { configPath = originalConfigPath }()

	cfg := loadConfig()

	if len(cfg.Severities) != 3 {
		t.Errorf("Expected 3 unique severities, got %d", len(cfg.Severities))
	}

	seen := map[string]bool{}
	for _, s := range cfg.Severities {
		if seen[s] {
			t.Errorf("Duplicate severity found: %s", s)
		}
		seen[s] = true
	}
}

func TestLoadConfig_EmptySeverities_FallsBackToDefault(t *testing.T) {
	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, "sonarsweep.json")

	jsonContent := `{
		"sonarqube_url": "http://test.com:9000",
		"severities": []
	}`
	os.WriteFile(tmpFile, []byte(jsonContent), 0644)

	originalConfigPath := configPath
	configPath = tmpFile
	defer func() { configPath = originalConfigPath }()

	cfg := loadConfig()

	if len(cfg.Severities) != 4 {
		t.Errorf("Expected 4 default severities for empty, got %d", len(cfg.Severities))
	}
}

func TestSaveConfig_AndLoadConfig_RoundTrip_WithSeverities(t *testing.T) {
	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, "sonarsweep.json")

	originalConfigPath := configPath
	configPath = tmpFile
	defer func() { configPath = originalConfigPath }()

	original := Config{
		SonarURL:          "http://roundtrip.test:9000",
		Projects:          []string{"project-a"},
		SoftwareQualities: []string{"SECURITY"},
		Severities:        []string{"BLOCKER", "HIGH"},
	}

	_ = saveConfig(original)
	loaded := loadConfig()

	if len(loaded.Severities) != len(original.Severities) {
		t.Errorf("Severities count mismatch: got %d, want %d", len(loaded.Severities), len(original.Severities))
	}
	for i, s := range original.Severities {
		if loaded.Severities[i] != s {
			t.Errorf("Severity[%d] mismatch: got %s, want %s", i, loaded.Severities[i], s)
		}
	}
}

func TestParseSeverities_NormalizesAndFiltersCLIInput(t *testing.T) {
	got := parseSeverities(" blocker , high, invalid, low, HIGH ")
	want := []string{"BLOCKER", "HIGH", "LOW"}
	if len(got) != len(want) {
		t.Fatalf("Expected %v, got %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("Expected[%d] = %s, got %s", i, want[i], got[i])
		}
	}
}

func TestLoadConfig_InvalidAndDuplicateSoftwareQualities(t *testing.T) {
	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, "sonarsweep.json")

	originalConfigPath := configPath
	configPath = tmpFile
	defer func() { configPath = originalConfigPath }()

	jsonContent := `{
		"sonarqube_url": "http://test.com:9000",
		"software_qualities": ["security", "INVALID", "SECURITY", "reliability"]
	}`
	_ = os.WriteFile(tmpFile, []byte(jsonContent), 0600)

	cfg := loadConfig()
	want := []string{"SECURITY", "RELIABILITY"}
	if len(cfg.SoftwareQualities) != len(want) {
		t.Fatalf("Expected %v, got %v", want, cfg.SoftwareQualities)
	}
	for i := range want {
		if cfg.SoftwareQualities[i] != want[i] {
			t.Errorf("Expected[%d] = %s, got %s", i, want[i], cfg.SoftwareQualities[i])
		}
	}
}

func TestParseSoftwareQualities_NormalizesAndFiltersCLIInput(t *testing.T) {
	got := parseSoftwareQualities(" security , invalid, maintainability, SECURITY ")
	want := []string{"SECURITY", "MAINTAINABILITY"}
	if len(got) != len(want) {
		t.Fatalf("Expected %v, got %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("Expected[%d] = %s, got %s", i, want[i], got[i])
		}
	}
}

func TestRemoveProjectFromSlice(t *testing.T) {
	initial := []string{"proj-a", "proj-b", "proj-c"}
	updated, removed := removeProjectFromSlice(initial, "proj-b")
	if !removed {
		t.Fatalf("Expected removed=true when project exists")
	}
	want := []string{"proj-a", "proj-c"}
	if len(updated) != len(want) || updated[0] != "proj-a" || updated[1] != "proj-c" {
		t.Errorf("Expected %v, got %v", want, updated)
	}

	_, removedMissing := removeProjectFromSlice(updated, "non-existent")
	if removedMissing {
		t.Errorf("Expected removed=false when project does not exist")
	}
}

func TestDetectSonarProperties_ParsesProjectKeyAndHostURL(t *testing.T) {
	tmpDir := t.TempDir()
	propsContent := `
# SonarQube configuration
sonar.projectKey = "my-org_backend-api"
sonar.projectName=Backend API
sonar.host.url = https://sonar.internal.example.com/
`
	if err := os.WriteFile(filepath.Join(tmpDir, "sonar-project.properties"), []byte(propsContent), 0600); err != nil {
		t.Fatalf("failed to write properties file: %v", err)
	}

	proj, host := detectSonarProperties(tmpDir)
	if proj != "my-org_backend-api" {
		t.Errorf("expected projectKey 'my-org_backend-api', got %q", proj)
	}
	if host != "https://sonar.internal.example.com" {
		t.Errorf("expected hostURL 'https://sonar.internal.example.com', got %q", host)
	}

	emptyProj, emptyHost := detectSonarProperties(t.TempDir())
	if emptyProj != "" || emptyHost != "" {
		t.Errorf("expected empty strings when file does not exist, got proj=%q host=%q", emptyProj, emptyHost)
	}
}





func TestResolveTarget_Precedence(t *testing.T) {
	withProps := t.TempDir()
	if err := os.WriteFile(filepath.Join(withProps, "sonar-project.properties"),
		[]byte("sonar.projectKey=repo-proj\nsonar.host.url=http://repo-host:9000/\n"), 0600); err != nil {
		t.Fatal(err)
	}
	noProps := t.TempDir()
	cfg := Config{SonarURL: "http://saved-host:9000", Projects: []string{"saved-proj"}}

	cases := []struct {
		name, dir, explicit, wantURL, wantProject string
		cfg                                       Config
	}{
		{"properties key uses properties host", withProps, "", "http://repo-host:9000", "repo-proj", cfg},
		{"explicit same key uses properties host", withProps, "repo-proj", "http://repo-host:9000", "repo-proj", cfg},
		{"explicit other key uses saved host", withProps, "other", "http://saved-host:9000", "other", cfg},
		{"no properties uses saved config", noProps, "", "http://saved-host:9000", "saved-proj", cfg},
		{"no saved URL falls back to properties host", withProps, "other", "http://repo-host:9000", "other", Config{}},
		{"nothing configured", noProps, "", "", "", Config{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotURL, gotProject := resolveTarget(tc.cfg, tc.dir, tc.explicit)
			if gotURL != tc.wantURL || gotProject != tc.wantProject {
				t.Errorf("got (%q, %q), want (%q, %q)", gotURL, gotProject, tc.wantURL, tc.wantProject)
			}
		})
	}
}
