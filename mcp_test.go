package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestServeMCP_InitializeListAndCallTools(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/issues/search":
			_ = json.NewEncoder(w).Encode(Response{
				Paging: Paging{Total: 1},
				Issues: []Issue{
					{
						Key:       "MCP-ISSUE-1",
						Rule:      "go:S100",
						Component: "mcp-proj:cmd/app.go",
						Line:      19,
						Message:   "Fix naming",
						Status:    "OPEN",
						Impacts: []struct {
							SoftwareQuality string `json:"softwareQuality"`
							Severity        string `json:"severity"`
						}{
							{SoftwareQuality: "MAINTAINABILITY", Severity: "HIGH"},
						},
					},
				},
			})
		case "/api/rules/show":
			_, _ = w.Write([]byte(`{"rule":{"key":"go:S100","name":"Naming convention","mdDesc":"Use MixedCaps."}}`))
		}
	}))
	defer srv.Close()

	tmpDir := t.TempDir()
	originalConfigPath := configPath
	configPath = filepath.Join(tmpDir, "config.json")
	defer func() { configPath = originalConfigPath }()

	t.Setenv("USER_TOKEN", "mcp-test-token")

	_ = saveConfig(Config{
		SonarURL:          srv.URL,
		Projects:          []string{"mcp-proj"},
		SoftwareQualities: []string{"MAINTAINABILITY"},
		Severities:        []string{"HIGH"},
	})

	requests := []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"sonarsweep_list_projects","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"sonarsweep_fetch_issues","arguments":{"project":"mcp-proj","severity":"HIGH"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"sonarsweep_explain_rule","arguments":{"rule":"go:S100"}}}`,
	}

	in := strings.NewReader(strings.Join(requests, "\n") + "\n")
	var out bytes.Buffer

	if err := serveMCP(in, &out); err != nil {
		t.Fatalf("serveMCP returned unexpected error: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 5 {
		t.Fatalf("expected 5 JSON-RPC responses (notification produces none), got %d:\n%s", len(lines), out.String())
	}

	if !strings.Contains(lines[1], "sonarsweep_fetch_issues") || !strings.Contains(lines[1], "sonarsweep_explain_rule") {
		t.Errorf("expected tools/list response to contain tool names, got: %s", lines[1])
	}
	if !strings.Contains(lines[2], "mcp-proj") {
		t.Errorf("expected sonarsweep_list_projects response to contain 'mcp-proj', got: %s", lines[2])
	}
	if !strings.Contains(lines[3], "MCP-ISSUE-1") || !strings.Contains(lines[3], "cmd/app.go") {
		t.Errorf("expected sonarsweep_fetch_issues response to contain 'MCP-ISSUE-1' and stripped file path, got: %s", lines[3])
	}
	if !strings.Contains(lines[4], "Use MixedCaps.") {
		t.Errorf("expected sonarsweep_explain_rule response to contain rule description, got: %s", lines[4])
	}
}

func TestServeMCP_ParseErrorAndRepoPathDetection(t *testing.T) {
	tmpDir := t.TempDir()
	originalConfigPath := configPath
	configPath = filepath.Join(tmpDir, "config.json")
	defer func() { configPath = originalConfigPath }()

	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "sonar-project.properties"),
		[]byte("sonar.projectKey=detected-proj\nsonar.host.url=http://detected:9000\n"), 0600); err != nil {
		t.Fatal(err)
	}

	args, _ := json.Marshal(map[string]string{"repo_path": repo})
	requests := []string{
		`this is not json`,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"sonarsweep_list_projects","arguments":` + string(args) + `}}`,
	}

	var out bytes.Buffer
	if err := serveMCP(strings.NewReader(strings.Join(requests, "\n")+"\n"), &out); err != nil {
		t.Fatalf("serveMCP returned unexpected error: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 responses, got %d:\n%s", len(lines), out.String())
	}
	if !strings.Contains(lines[0], `"code":-32700`) || !strings.Contains(lines[0], `"id":null`) {
		t.Errorf("expected JSON-RPC parse error with null id, got: %s", lines[0])
	}
	if !strings.Contains(lines[1], "detected-proj") || !strings.Contains(lines[1], "http://detected:9000") {
		t.Errorf("expected repo_path detection of project and host, got: %s", lines[1])
	}
}

func runMCP(t *testing.T, requests ...string) []map[string]interface{} {
	t.Helper()
	var out bytes.Buffer
	if err := serveMCP(strings.NewReader(strings.Join(requests, "\n")+"\n"), &out); err != nil {
		t.Fatalf("serveMCP returned unexpected error: %v", err)
	}
	var responses []map[string]interface{}
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var resp map[string]interface{}
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			t.Fatalf("invalid JSON-RPC response %q: %v", line, err)
		}
		responses = append(responses, resp)
	}
	return responses
}

func toolText(t *testing.T, resp map[string]interface{}) (string, bool) {
	t.Helper()
	result, ok := resp["result"].(map[string]interface{})
	if !ok {
		t.Fatalf("expected a result, got %v", resp)
	}
	content := result["content"].([]interface{})
	isError, _ := result["isError"].(bool)
	return content[0].(map[string]interface{})["text"].(string), isError
}

func setupMCPCoverageEnv(t *testing.T, srvURL string) {
	t.Helper()
	originalConfigPath := configPath
	configPath = filepath.Join(t.TempDir(), "config.json")
	t.Cleanup(func() { configPath = originalConfigPath })
	t.Setenv("USER_TOKEN", "mcp-test-token")
	_ = saveConfig(Config{SonarURL: srvURL, Projects: []string{"cov-proj"}})
}

func TestServeMCP_CoverageToolsAndPrompt(t *testing.T) {
	srv, fake := newFakeCoverageServer(t, map[string]func(w http.ResponseWriter, r *http.Request){
		"/api/measures/component":          writeJSON(measuresBody),
		"/api/qualitygates/project_status": writeJSON(gateBody),
		"/api/measures/component_tree": writeJSON(`{"components":[
			{"key":"cov-proj:src/a.go","path":"src/a.go","measures":[{"metric":"uncovered_lines","value":"40"}]}
		]}`),
		"/api/sources/lines": writeJSON(sourcesBody),
	})
	setupMCPCoverageEnv(t, srv.URL)
	repo := t.TempDir()

	absFile, _ := json.Marshal(filepath.Join(repo, "src", "x.go"))
	repoArg, _ := json.Marshal(repo)
	responses := runMCP(t,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"sonarsweep_get_coverage","arguments":{"branch":"main","limit":3.0}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"sonarsweep_get_uncovered_lines","arguments":{"file":`+string(absFile)+`,"repo_path":`+string(repoArg)+`}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"prompts/list"}`,
		`{"jsonrpc":"2.0","id":6,"method":"prompts/get","params":{"name":"increase_coverage","arguments":{"target":"85%","branch":"main"}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"prompts/get","params":{"name":"nope"}}`,
		`{"jsonrpc":"2.0","id":8,"method":"prompts/get","params":{"name":"increase_coverage","arguments":{"target":90,"file":"src/a.go","pr":"12"}}}`,
	)
	if len(responses) != 8 {
		t.Fatalf("expected 8 responses, got %d", len(responses))
	}

	caps := responses[0]["result"].(map[string]interface{})["capabilities"].(map[string]interface{})
	if _, ok := caps["prompts"]; !ok {
		t.Errorf("expected prompts capability, got %v", caps)
	}

	tools := responses[1]["result"].(map[string]interface{})["tools"].([]interface{})
	names := map[string]bool{}
	for _, tool := range tools {
		names[tool.(map[string]interface{})["name"].(string)] = true
	}
	for _, want := range []string{"sonarsweep_list_projects", "sonarsweep_fetch_issues", "sonarsweep_explain_rule", "sonarsweep_get_coverage", "sonarsweep_get_uncovered_lines"} {
		if !names[want] {
			t.Errorf("expected tool %s in tools/list", want)
		}
	}

	text, isErr := toolText(t, responses[2])
	if isErr {
		t.Fatalf("sonarsweep_get_coverage returned error: %s", text)
	}
	var rep CoverageReport
	if err := json.Unmarshal([]byte(text), &rep); err != nil {
		t.Fatalf("coverage result is not a CoverageReport: %v\n%s", err, text)
	}
	if rep.Project != "cov-proj" || rep.Branch != "main" || *rep.Overall.Coverage != 85.4 || len(rep.Files) != 1 || rep.QualityGate == nil {
		t.Errorf("unexpected coverage report: %s", text)
	}
	if ps := fake.query("/api/measures/component_tree").Get("ps"); ps != "3" {
		t.Errorf("expected limit 3 sent as ps, got %q", ps)
	}

	text, isErr = toolText(t, responses[3])
	if isErr {
		t.Fatalf("sonarsweep_get_uncovered_lines returned error: %s", text)
	}
	if key := fake.query("/api/sources/lines").Get("key"); key != "cov-proj:src/x.go" {
		t.Errorf("expected absolute file relativized to repo_path, got key %q", key)
	}
	if !strings.Contains(text, `"4-6"`) {
		t.Errorf("expected uncovered ranges in result, got %s", text)
	}

	prompts := responses[4]["result"].(map[string]interface{})["prompts"].([]interface{})
	if len(prompts) != 1 || prompts[0].(map[string]interface{})["name"] != "increase_coverage" {
		t.Errorf("unexpected prompts/list result: %v", prompts)
	}

	msgs := responses[5]["result"].(map[string]interface{})["messages"].([]interface{})
	msg := msgs[0].(map[string]interface{})
	promptText := msg["content"].(map[string]interface{})["text"].(string)
	if msg["role"] != "user" || !strings.Contains(promptText, "at least 85%") ||
		!strings.Contains(promptText, `branch="main"`) || !strings.Contains(promptText, "sonarsweep_get_uncovered_lines") {
		t.Errorf("unexpected prompt message: %v", msg)
	}

	if errObj, ok := responses[6]["error"].(map[string]interface{}); !ok || errObj["code"].(float64) != -32602 {
		t.Errorf("expected -32602 for unknown prompt, got %v", responses[6])
	}

	result, ok := responses[7]["result"].(map[string]interface{})
	if !ok {
		t.Fatalf("expected numeric prompt argument to be accepted, got %v", responses[7])
	}
	promptText = result["messages"].([]interface{})[0].(map[string]interface{})["content"].(map[string]interface{})["text"].(string)
	for _, want := range []string{"at least 90%", `file="src/a.go"`, `pr="12"`, "new_code=true", "working only on src/a.go"} {
		if !strings.Contains(promptText, want) {
			t.Errorf("expected prompt to contain %q, got:\n%s", want, promptText)
		}
	}
}

func TestServeMCP_CoverageToolArgumentErrors(t *testing.T) {
	srv, _ := newFakeCoverageServer(t, nil)
	setupMCPCoverageEnv(t, srv.URL)
	repo := t.TempDir()
	outside, _ := json.Marshal(filepath.Join(filepath.Dir(repo), "elsewhere.go"))
	repoArg, _ := json.Marshal(repo)

	responses := runMCP(t,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"sonarsweep_get_uncovered_lines","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"sonarsweep_get_uncovered_lines","arguments":{"file":`+string(outside)+`,"repo_path":`+string(repoArg)+`}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"sonarsweep_get_coverage","arguments":{"limit":"ten"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"sonarsweep_get_coverage","arguments":{}}}`,
	)
	wants := []string{"Missing required argument: 'file'", "not inside the repository", "Invalid arguments", "Status Code: 404"}
	for i, want := range wants {
		text, isErr := toolText(t, responses[i])
		if !isErr || !strings.Contains(text, want) {
			t.Errorf("response %d: expected error containing %q, got isError=%v %q", i+1, want, isErr, text)
		}
	}
}

func TestRepoRelativeFile(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "src"), 0700); err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(repo, "src", "a.go")
	if err := os.WriteFile(real, []byte("package a\n"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "repo-link")
	if err := os.Symlink(repo, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	cases := []struct {
		file, repo, want string
		wantErr          bool
	}{
		{file: "src/a.go", repo: repo, want: "src/a.go"},
		{file: real, repo: repo, want: "src/a.go"},
		{file: filepath.Join(link, "src", "a.go"), repo: repo, want: "src/a.go"},
		{file: real, repo: link, want: "src/a.go"},
		{file: filepath.Join(filepath.Dir(repo), "other.go"), repo: repo, wantErr: true},
		{file: repo, repo: repo, wantErr: true},
	}
	for _, c := range cases {
		got, err := repoRelativeFile(c.file, c.repo)
		if c.wantErr {
			if err == nil {
				t.Errorf("repoRelativeFile(%q, %q) = %q, want error", c.file, c.repo, got)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("repoRelativeFile(%q, %q) = %q, %v; want %q", c.file, c.repo, got, err, c.want)
		}
	}
}
