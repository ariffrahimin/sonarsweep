package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

func TestFetchIssues_CapsAtSonarQube10000ResultLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, _ := strconv.Atoi(r.URL.Query().Get("p"))
		ps, _ := strconv.Atoi(r.URL.Query().Get("ps"))
		if p*ps > 10000 {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(Response{
				Errors: []struct {
					Msg string `json:"msg"`
				}{{Msg: "Can return only the first 10000 results"}},
			})
			return
		}

		batch := make([]Issue, ps)
		for i := range batch {
			batch[i] = Issue{Key: strconv.Itoa((p-1)*ps + i), Severity: "LOW"}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(Response{
			Paging: Paging{Total: 12000},
			Issues: batch,
		})
	}))
	defer srv.Close()

	originalURL := SONAR_URL
	SONAR_URL = srv.URL
	defer func() { SONAR_URL = originalURL }()

	issues, err := fetchIssues("huge-proj", "token", []string{"SECURITY"}, []string{"LOW"}, false)
	if err != nil {
		t.Fatalf("expected fetchIssues to stop at 10000 limit without error, got: %v", err)
	}
	if len(issues) != 10000 {
		t.Errorf("expected 10000 issues, got %d", len(issues))
	}
}

func TestIsValidURL(t *testing.T) {
	cases := []struct {
		input string
		want  bool
	}{
		{"http://localhost:9000", true},
		{"https://sonar.example.com/", true},
		{"ftp://sonar.example.com", false},
		{"http://", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := isValidURL(tc.input); got != tc.want {
			t.Errorf("isValidURL(%q) = %v, want %v", tc.input, got, tc.want)
		}
	}
}

func TestFetchIssues_MapsHighestMatchingImpactSeverityAndPreservesLegacyFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := Response{
			Paging: Paging{Total: 2},
			Issues: []Issue{
				{
					Key:      "issue-multi-impact",
					Severity: "MAJOR",
					Impacts: []struct {
						SoftwareQuality string `json:"softwareQuality"`
						Severity        string `json:"severity"`
					}{
						{SoftwareQuality: "MAINTAINABILITY", Severity: "LOW"},
						{SoftwareQuality: "SECURITY", Severity: "BLOCKER"},
					},
				},
				{
					Key:      "issue-legacy-no-impacts",
					Severity: "HIGH",
				},
			},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer srv.Close()

	originalURL := SONAR_URL
	SONAR_URL = srv.URL
	defer func() { SONAR_URL = originalURL }()

	issues, err := fetchIssues("test-proj", "token-123", []string{"MAINTAINABILITY", "SECURITY"}, []string{"BLOCKER", "HIGH", "LOW"}, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(issues) != 2 {
		t.Fatalf("expected 2 issues, got %d", len(issues))
	}
	if issues[0].Severity != "BLOCKER" {
		t.Errorf("expected highest matching impact severity BLOCKER, got %s", issues[0].Severity)
	}
	if issues[0].SoftwareQuality != "SECURITY" {
		t.Errorf("expected highest matching impact software quality SECURITY, got %s", issues[0].SoftwareQuality)
	}
	if issues[1].Severity != "HIGH" {
		t.Errorf("expected legacy issue without impacts to preserve HIGH, got %s", issues[1].Severity)
	}
}

func TestFetchIssuesWithOptions_PassesBranchAndPullRequestAndReportsTruncation(t *testing.T) {
	var gotBranch, gotPR string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBranch = r.URL.Query().Get("branch")
		gotPR = r.URL.Query().Get("pullRequest")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(Response{
			Paging: Paging{Total: 12500},
			Issues: []Issue{},
		})
	}))
	defer srv.Close()

	res, err := fetchIssuesWithOptions(FetchOptions{
		BaseURL:           srv.URL,
		ProjectKey:        "my-proj",
		Token:             "tok",
		SoftwareQualities: []string{"SECURITY"},
		Severities:        []string{"HIGH"},
		IsNewCodePeriod:   true,
		Branch:            "feature/login",
		PullRequest:       "42",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotBranch != "feature/login" {
		t.Errorf("expected branch query param 'feature/login', got %q", gotBranch)
	}
	if gotPR != "42" {
		t.Errorf("expected pullRequest query param '42', got %q", gotPR)
	}
	if !res.Truncated || res.Total != 12500 {
		t.Errorf("expected Truncated=true and Total=12500, got Truncated=%v Total=%d", res.Truncated, res.Total)
	}
}

func TestFetchRuleDetails_ParsesDescriptionSectionsAndLegacyDesc(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/rules/show" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		key := r.URL.Query().Get("key")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"rule": {
				"key": "` + key + `",
				"name": "Functions should not have too many parameters",
				"severity": "MAJOR",
				"type": "CODE_SMELL",
				"descriptionSections": [
					{"key": "root_cause", "content": "<p>Too many parameters make functions hard to read.</p>"},
					{"key": "how_to_fix", "content": "<p>Group related parameters into a struct.</p>"}
				]
			}
		}`))
	}))
	defer srv.Close()

	detail, err := fetchRuleDetails(srv.URL, "token-123", "go:S107")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if detail.Key != "go:S107" || detail.Name != "Functions should not have too many parameters" {
		t.Errorf("unexpected rule metadata: %+v", detail)
	}
	if !strings.Contains(detail.Description, "Too many parameters make functions hard to read.") ||
		!strings.Contains(detail.Description, "Group related parameters into a struct.") ||
		strings.Contains(detail.Description, "<p>") {
		t.Errorf("expected HTML-stripped description with both sections, got: %q", detail.Description)
	}
}

func TestIssue_SeverityMapping(t *testing.T) {
	issue := Issue{
		Key:       "test-key-123",
		Rule:      "java:S1234",
		Severity:  "HIGH",
		Component: "test-project:src/Main.java",
		Line:      42,
		Message:   "Test issue message",
		Status:    "OPEN",
	}

	if issue.Severity != "HIGH" {
		t.Errorf("Expected Severity HIGH, got %s", issue.Severity)
	}
	if issue.Line != 42 {
		t.Errorf("Expected Line 42, got %d", issue.Line)
	}
}

func TestIssue_Impacts(t *testing.T) {
	issue := Issue{
		Key:       "test-key-456",
		Rule:      "java:S5678",
		Severity:  "MEDIUM",
		Component: "test-project:src/Test.java",
		Impacts: []struct {
			SoftwareQuality string `json:"softwareQuality"`
			Severity        string `json:"severity"`
		}{
			{SoftwareQuality: "MAINTAINABILITY", Severity: "MEDIUM"},
			{SoftwareQuality: "RELIABILITY", Severity: "LOW"},
		},
	}

	if len(issue.Impacts) != 2 {
		t.Errorf("Expected 2 impacts, got %d", len(issue.Impacts))
	}

	if issue.Impacts[0].SoftwareQuality != "MAINTAINABILITY" {
		t.Errorf("Expected first impact MAINTAINABILITY, got %s", issue.Impacts[0].SoftwareQuality)
	}
}

func TestFetchIssues_LabelsIssueWithRequestedSeverityNotHigherUnrequestedImpact(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(Response{
			Paging: Paging{Total: 1},
			Issues: []Issue{{
				Key:      "mixed",
				Severity: "MAJOR",
				Impacts: []struct {
					SoftwareQuality string `json:"softwareQuality"`
					Severity        string `json:"severity"`
				}{
					{SoftwareQuality: "MAINTAINABILITY", Severity: "HIGH"},
					{SoftwareQuality: "SECURITY", Severity: "LOW"},
				},
			}},
		})
	}))
	defer srv.Close()

	res, err := fetchIssuesWithOptions(FetchOptions{
		BaseURL:           srv.URL,
		ProjectKey:        "p",
		Token:             "t",
		SoftwareQualities: []string{"MAINTAINABILITY", "SECURITY"},
		Severities:        []string{"LOW"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := res.Issues[0]; got.Severity != "LOW" || got.SoftwareQuality != "SECURITY" {
		t.Errorf("expected LOW/SECURITY (the impact that matched the filter), got %s/%s", got.Severity, got.SoftwareQuality)
	}
}

func TestNormalizeProjectKey(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "plain project key",
			input:    "user-management-web-stg",
			expected: "user-management-web-stg",
		},
		{
			name:     "full overview URL",
			input:    "https://sonarqube.ade.aero/project/overview?id=user-management-web-stg",
			expected: "user-management-web-stg",
		},
		{
			name:     "relative overview path",
			input:    "project/overview?id=user-management-web-dev",
			expected: "user-management-web-dev",
		},
		{
			name:     "dashboard URL with extra params",
			input:    "https://sonarqube.ade.aero/dashboard?id=my-proj&branch=main",
			expected: "my-proj",
		},
		{
			name:     "whitespace trimmed",
			input:    "  user-management-web-stg  ",
			expected: "user-management-web-stg",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := normalizeProjectKey(tt.input); got != tt.expected {
				t.Errorf("normalizeProjectKey(%q) = %q, want %q", tt.input, got, tt.expected)
			}
		})
	}
}

func TestFetchIssues_UnauthorizedEmptyBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	prevURL := SONAR_URL
	SONAR_URL = srv.URL
	defer func() { SONAR_URL = prevURL }()

	_, err := fetchIssues("user-management-web-stg", "bad-token", []string{"MAINTAINABILITY"}, []string{"HIGH"}, true)
	if err == nil {
		t.Fatal("expected error for 401 response, got nil")
	}
	if !strings.Contains(err.Error(), "Status Code: 401") {
		t.Errorf("expected Status Code: 401 in error, got: %v", err)
	}
	if strings.Contains(err.Error(), "EOF") {
		t.Errorf("expected HTTP status error instead of JSON EOF, got: %v", err)
	}
}

func TestFetchIssues_ModernQueryParams(t *testing.T) {
	var gotComponents, gotIssueStatuses string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotComponents = r.URL.Query().Get("components")
		gotIssueStatuses = r.URL.Query().Get("issueStatuses")
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"paging":{"total":1},"issues":[{"key":"k1","rule":"r1","component":"user-management-web-stg:a.ts","impacts":[{"softwareQuality":"MAINTAINABILITY","severity":"HIGH"}]}]}`))
	}))
	defer srv.Close()

	prevURL := SONAR_URL
	SONAR_URL = srv.URL
	defer func() { SONAR_URL = prevURL }()

	issues, err := fetchIssues("https://sonarqube.ade.aero/project/overview?id=user-management-web-stg", "tok", []string{"MAINTAINABILITY"}, []string{"HIGH"}, true)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotComponents != "user-management-web-stg" {
		t.Errorf("expected components=user-management-web-stg, got %q", gotComponents)
	}
	if gotIssueStatuses != "OPEN,CONFIRMED" {
		t.Errorf("expected issueStatuses=OPEN,CONFIRMED, got %q", gotIssueStatuses)
	}
	if len(issues) != 1 || issues[0].Severity != "HIGH" {
		t.Errorf("unexpected issues: %+v", issues)
	}
}

// newVersionedServer fakes a SonarQube server whose /api/server/version answers
// with the given status and body, and counts the /api/issues/search calls.
func newVersionedServer(t *testing.T, status int, versionBody string) (srv *httptest.Server, searchCalls *atomic.Int32) {
	t.Helper()
	searchCalls = &atomic.Int32{}
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, _, ok := r.BasicAuth(); !ok || user != "tok" {
			t.Errorf("expected basic auth with the token on %s, got user %q", r.URL.Path, user)
		}
		switch r.URL.Path {
		case "/api/server/version":
			w.WriteHeader(status)
			_, _ = w.Write([]byte(versionBody))
		case "/api/issues/search":
			searchCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"paging":{"total":1},"issues":[{"key":"k1","component":"p:a.go"}]}`))
		default:
			t.Errorf("unexpected request to %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, searchCalls
}

func versionTestOptions(baseURL string) FetchOptions {
	return FetchOptions{
		BaseURL:           baseURL,
		ProjectKey:        "p",
		Token:             "tok",
		SoftwareQualities: []string{"SECURITY"},
		Severities:        []string{"HIGH"},
	}
}

func TestFetchIssues_RejectsServerOlderThan104(t *testing.T) {
	for _, version := range []string{"8.9.10.61524", "9.9.8.100196", "10.3.0.82913"} {
		t.Run(version, func(t *testing.T) {
			srv, searchCalls := newVersionedServer(t, http.StatusOK, version)

			_, err := fetchIssuesWithOptions(versionTestOptions(srv.URL))
			if err == nil {
				t.Fatalf("expected an error for SonarQube %s, got nil", version)
			}
			for _, want := range []string{version, "10.4 or newer"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("expected error to contain %q, got: %v", want, err)
				}
			}
			if n := searchCalls.Load(); n != 0 {
				t.Errorf("expected /api/issues/search not to be called, got %d calls", n)
			}
		})
	}
}

func TestFetchIssues_AcceptsSupportedOrUndeterminableVersion(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
	}{
		{"10.4", http.StatusOK, "10.4.0.87286"},
		{"10.7", http.StatusOK, "10.7.0.96327"},
		{"2025.1", http.StatusOK, "2025.1.0.102418"},
		{"26.12", http.StatusOK, "26.12.0.136340"},
		{"JSON body", http.StatusOK, `{"version":"9.9.8.100196"}`},
		{"HTML body", http.StatusOK, "<html><body>9.9</body></html>"},
		{"empty body", http.StatusOK, ""},
		{"not found", http.StatusNotFound, ""},
		{"error status with version body", http.StatusInternalServerError, "9.9.8.100196"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv, searchCalls := newVersionedServer(t, tt.status, tt.body)

			res, err := fetchIssuesWithOptions(versionTestOptions(srv.URL))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(res.Issues) != 1 || searchCalls.Load() != 1 {
				t.Errorf("expected 1 issue from 1 search call, got %d issues from %d calls", len(res.Issues), searchCalls.Load())
			}
		})
	}
}

func TestFetchIssues_VersionRequestNetworkErrorIsIgnored(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/server/version" {
			panic(http.ErrAbortHandler) // drops the connection without a response
		}
		_, _ = w.Write([]byte(`{"paging":{"total":1},"issues":[{"key":"k1"}]}`))
	}))
	defer srv.Close()

	res, err := fetchIssuesWithOptions(versionTestOptions(srv.URL))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res.Issues) != 1 {
		t.Errorf("expected 1 issue, got %d", len(res.Issues))
	}
}

func TestParseServerVersion(t *testing.T) {
	tests := []struct {
		input        string
		major, minor int
		ok           bool
		supported    bool
	}{
		{"8.9.10.61524", 8, 9, true, false},
		{"9.9.8.100196", 9, 9, true, false},
		{"9.10", 9, 10, true, false},
		{"10.3.0.82913", 10, 3, true, false},
		{"10.4", 10, 4, true, true},
		{"10.4.0.87286", 10, 4, true, true},
		{"10.10.0.1", 10, 10, true, true},
		{"25.1.0.102122", 25, 1, true, true},
		{"26.12.0.136340", 26, 12, true, true},
		{"2025.1.0.102418", 2025, 1, true, true},
		{" 9.9.8.100196\n", 9, 9, true, false},
		{"10.5-SNAPSHOT", 10, 5, true, true},
		{input: ""},
		{input: "10"},
		{input: "v9.9"},
		{input: "9.9 is old"},
		{input: `{"version":"9.9"}`},
		{input: "<html>9.9</html>"},
		{input: "99999999999999999999.1"},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			major, minor, ok := parseServerVersion(tt.input)
			if major != tt.major || minor != tt.minor || ok != tt.ok {
				t.Fatalf("parseServerVersion(%q) = %d, %d, %v, want %d, %d, %v", tt.input, major, minor, ok, tt.major, tt.minor, tt.ok)
			}
			if ok && isSupportedServerVersion(major, minor) != tt.supported {
				t.Errorf("isSupportedServerVersion(%d, %d) = %v, want %v", major, minor, !tt.supported, tt.supported)
			}
		})
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCheckServerVersion_ExemptsSonarQubeCloud(t *testing.T) {
	tests := []struct {
		baseURL string
		exempt  bool
	}{
		{"https://sonarcloud.io", true},
		{"https://sonarcloud.io/", true},
		{"https://SonarCloud.io:443", true},
		{"https://sonarqube.us", true},
		{"https://eu.sonarcloud.io", true},
		{"https://api.sonarqube.us", true},
		{"https://notsonarcloud.io", false},
		{"https://sonarcloud.io.example.com", false},
		{"https://example.com/sonarcloud.io", false},
		{"http://localhost:9000", false},
	}
	for _, tt := range tests {
		t.Run(tt.baseURL, func(t *testing.T) {
			client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader("8.0.0.77000")),
					Request:    r,
				}, nil
			})}
			err := checkServerVersion(client, tt.baseURL, "tok")
			if exempt := err == nil; exempt != tt.exempt {
				t.Errorf("checkServerVersion(%q) error = %v, want exempt = %v", tt.baseURL, err, tt.exempt)
			}
		})
	}
}
