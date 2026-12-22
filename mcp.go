package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/joho/godotenv"
)

type jsonRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  interface{}     `json:"result,omitempty"`
	Error   *jsonRPCError   `json:"error,omitempty"`
}

type jsonRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpTool struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description"`
	InputSchema map[string]interface{} `json:"inputSchema"`
}

type mcpContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type mcpToolResult struct {
	Content []mcpContent `json:"content"`
	IsError bool         `json:"isError,omitempty"`
}

func resolveToken() string {
	_ = godotenv.Load()
	token := os.Getenv("USER_TOKEN")
	if token == "" {
		token, _ = GetToken()
	}
	return token
}

// resolveSonarContext resolves the server URL and project key for an MCP call.
// repoPath is the directory searched for sonar-project.properties; it defaults
// to the server's working directory, which MCP clients do not always set to the
// user's repository.
func resolveSonarContext(explicitProject, repoPath string) (baseURL, projectKey string, cfg Config) {
	cfg = loadConfig()
	if strings.TrimSpace(repoPath) == "" {
		repoPath = "."
	}
	baseURL, projectKey = resolveTarget(cfg, repoPath, explicitProject)
	return baseURL, projectKey, cfg
}

func serveMCP(in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	enc := json.NewEncoder(out)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		var req jsonRPCRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			_ = enc.Encode(jsonRPCResponse{
				JSONRPC: "2.0",
				ID:      json.RawMessage("null"),
				Error:   &jsonRPCError{Code: -32700, Message: "Parse error"},
			})
			continue
		}

		// JSON-RPC notifications have no ID and expect no response
		if len(req.ID) == 0 || string(req.ID) == "null" {
			continue
		}

		switch req.Method {
		case "initialize":
			_ = enc.Encode(jsonRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: map[string]interface{}{
					"protocolVersion": "2024-11-05",
					"capabilities": map[string]interface{}{
						"tools":   map[string]interface{}{},
						"prompts": map[string]interface{}{},
					},
					"serverInfo": map[string]interface{}{
						"name":    "sonarsweep",
						"version": VERSION,
					},
				},
			})

		case "ping":
			_ = enc.Encode(jsonRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result:  map[string]interface{}{},
			})

		case "tools/list":
			tools := []mcpTool{
				{
					Name:        "sonarsweep_list_projects",
					Description: "List configured SonarQube projects, server URL, and any project key auto-detected from sonar-project.properties in the repository.",
					InputSchema: map[string]interface{}{
						"type": "object",
						"properties": map[string]interface{}{
							"repo_path": map[string]interface{}{
								"type":        "string",
								"description": "Absolute path of the repository root, used to find sonar-project.properties (optional; defaults to the server's working directory)",
							},
						},
					},
				},
				{
					Name:        "sonarsweep_fetch_issues",
					Description: "Fetch open SonarQube issues for a project without needing sonar-scanner CLI. Returns repo-relative file paths, line numbers, impact severities, software qualities, and rule keys. By default only issues in the new code period are returned; set overall=true for all open issues.",
					InputSchema: map[string]interface{}{
						"type": "object",
						"properties": map[string]interface{}{
							"project": map[string]interface{}{
								"type":        "string",
								"description": "SonarQube project key (optional if sonar-project.properties or saved projects exist)",
							},
							"severity": map[string]interface{}{
								"type":        "string",
								"description": "Comma-separated severities: BLOCKER,HIGH,MEDIUM,LOW",
							},
							"quality": map[string]interface{}{
								"type":        "string",
								"description": "Comma-separated software qualities: SECURITY,RELIABILITY,MAINTAINABILITY",
							},
							"branch": map[string]interface{}{
								"type":        "string",
								"description": "Branch name to query (optional)",
							},
							"pr": map[string]interface{}{
								"type":        "string",
								"description": "Pull request ID to query (optional)",
							},
							"overall": map[string]interface{}{
								"type":        "boolean",
								"description": "If true, fetch issues across overall code instead of new code period only (default false)",
							},
							"repo_path": map[string]interface{}{
								"type":        "string",
								"description": "Absolute path of the repository root, used to find sonar-project.properties (optional; defaults to the server's working directory)",
							},
						},
					},
				},
				{
					Name:        "sonarsweep_explain_rule",
					Description: "Fetch the SonarQube rule description, root cause, and remediation instructions for a given rule key (e.g. 'go:S100').",
					InputSchema: map[string]interface{}{
						"type": "object",
						"properties": map[string]interface{}{
							"rule": map[string]interface{}{
								"type":        "string",
								"description": "SonarQube rule key (e.g. 'go:S100', 'typescript:S6759')",
							},
							"repo_path": map[string]interface{}{
								"type":        "string",
								"description": "Absolute path of the repository root, used to find sonar-project.properties (optional; defaults to the server's working directory)",
							},
						},
						"required": []string{"rule"},
					},
				},
				{
					Name:        "sonarsweep_get_coverage",
					Description: "Show SonarQube test coverage for a project: overall and new-code coverage, line and condition coverage, uncovered lines and conditions, the coverage conditions of the quality gate (the target to reach), and the files with the most uncovered lines. Use it when the user asks to show, check, or increase test coverage; then call sonarsweep_get_uncovered_lines for the files to test.",
					InputSchema: map[string]interface{}{
						"type": "object",
						"properties": map[string]interface{}{
							"project": map[string]interface{}{
								"type":        "string",
								"description": "SonarQube project key (optional if sonar-project.properties or saved projects exist)",
							},
							"branch": map[string]interface{}{
								"type":        "string",
								"description": "Branch name to query (optional)",
							},
							"pr": map[string]interface{}{
								"type":        "string",
								"description": "Pull request ID to query (optional; files are then ranked by new-code uncovered lines)",
							},
							"new_code": map[string]interface{}{
								"type":        "boolean",
								"description": "If true, rank files by uncovered lines in the new code period instead of overall code (default false). The summary always includes both.",
							},
							"limit": map[string]interface{}{
								"type":        "integer",
								"description": "How many files to list, most uncovered lines first (default 10, max 500)",
							},
							"repo_path": map[string]interface{}{
								"type":        "string",
								"description": "Absolute path of the repository root, used to find sonar-project.properties (optional; defaults to the server's working directory)",
							},
						},
					},
				},
				{
					Name:        "sonarsweep_get_uncovered_lines",
					Description: "List the lines of one file that SonarQube reports as not covered by tests, as line numbers and ranges, plus lines whose conditions (branches) are only partially covered. Use it to decide which tests to write when increasing coverage.",
					InputSchema: map[string]interface{}{
						"type": "object",
						"properties": map[string]interface{}{
							"file": map[string]interface{}{
								"type":        "string",
								"description": "File path relative to the repository root, as returned in 'files' by sonarsweep_get_coverage (e.g. 'src/service/user.go'). An absolute path inside repo_path is also accepted.",
							},
							"project": map[string]interface{}{
								"type":        "string",
								"description": "SonarQube project key (optional if sonar-project.properties or saved projects exist)",
							},
							"branch": map[string]interface{}{
								"type":        "string",
								"description": "Branch name to query (optional)",
							},
							"pr": map[string]interface{}{
								"type":        "string",
								"description": "Pull request ID to query (optional)",
							},
							"new_code": map[string]interface{}{
								"type":        "boolean",
								"description": "If true, only report lines in the new code period (default false)",
							},
							"repo_path": map[string]interface{}{
								"type":        "string",
								"description": "Absolute path of the repository root, used to find sonar-project.properties and to relativize an absolute 'file' (optional; defaults to the server's working directory)",
							},
						},
						"required": []string{"file"},
					},
				},
			}
			_ = enc.Encode(jsonRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: map[string]interface{}{
					"tools": tools,
				},
			})

		case "tools/call":
			var callParams struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			if err := json.Unmarshal(req.Params, &callParams); err != nil {
				_ = enc.Encode(jsonRPCResponse{
					JSONRPC: "2.0",
					ID:      req.ID,
					Error:   &jsonRPCError{Code: -32602, Message: "Invalid tool call params"},
				})
				continue
			}

			result := handleMCPToolCall(callParams.Name, callParams.Arguments)
			_ = enc.Encode(jsonRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result:  result,
			})

		case "prompts/list":
			_ = enc.Encode(jsonRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result: map[string]interface{}{
					"prompts": mcpPrompts,
				},
			})

		case "prompts/get":
			var getParams struct {
				Name      string                 `json:"name"`
				Arguments map[string]interface{} `json:"arguments"`
			}
			if err := json.Unmarshal(req.Params, &getParams); err != nil {
				_ = enc.Encode(jsonRPCResponse{
					JSONRPC: "2.0",
					ID:      req.ID,
					Error:   &jsonRPCError{Code: -32602, Message: "Invalid prompt params"},
				})
				continue
			}
			result, ok := getMCPPrompt(getParams.Name, getParams.Arguments)
			if !ok {
				_ = enc.Encode(jsonRPCResponse{
					JSONRPC: "2.0",
					ID:      req.ID,
					Error:   &jsonRPCError{Code: -32602, Message: fmt.Sprintf("Unknown prompt: %s", getParams.Name)},
				})
				continue
			}
			_ = enc.Encode(jsonRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Result:  result,
			})

		default:
			_ = enc.Encode(jsonRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &jsonRPCError{Code: -32601, Message: fmt.Sprintf("Method not found: %s", req.Method)},
			})
		}
	}

	return scanner.Err()
}

func handleMCPToolCall(name string, rawArgs json.RawMessage) mcpToolResult {
	switch name {
	case "sonarsweep_list_projects":
		var args struct {
			RepoPath string `json:"repo_path"`
		}
		if len(rawArgs) > 0 {
			_ = json.Unmarshal(rawArgs, &args)
		}
		repoPath := args.RepoPath
		if strings.TrimSpace(repoPath) == "" {
			repoPath = "."
		}
		baseURL, detectedProj, cfg := resolveSonarContext("", repoPath)
		cwdProj, _ := detectSonarProperties(repoPath)
		payload, _ := json.MarshalIndent(map[string]interface{}{
			"sonarqube_url":         baseURL,
			"configured_projects":   cfg.Projects,
			"detected_repo_project": cwdProj,
			"default_project":       detectedProj,
		}, "", "  ")
		return mcpToolResult{Content: []mcpContent{{Type: "text", Text: string(payload)}}}

	case "sonarsweep_fetch_issues":
		var args struct {
			Project  string `json:"project"`
			Severity string `json:"severity"`
			Quality  string `json:"quality"`
			Branch   string `json:"branch"`
			PR       string `json:"pr"`
			Overall  bool   `json:"overall"`
			RepoPath string `json:"repo_path"`
		}
		if len(rawArgs) > 0 {
			_ = json.Unmarshal(rawArgs, &args)
		}

		baseURL, projectKey, cfg := resolveSonarContext(args.Project, args.RepoPath)
		if baseURL == "" {
			return mcpToolResult{
				IsError: true,
				Content: []mcpContent{{Type: "text", Text: "SonarQube URL is not configured. Run 'sonarsweep --set-url <url>' or add sonar.host.url to sonar-project.properties."}},
			}
		}
		if projectKey == "" {
			return mcpToolResult{
				IsError: true,
				Content: []mcpContent{{Type: "text", Text: "No project key specified or detected. Pass 'project' or add sonar.projectKey to sonar-project.properties."}},
			}
		}
		token := resolveToken()
		if token == "" {
			return mcpToolResult{
				IsError: true,
				Content: []mcpContent{{Type: "text", Text: "Authentication token missing. Run 'sonarsweep --set-token <token>' or set USER_TOKEN."}},
			}
		}

		severities := cfg.Severities
		if args.Severity != "" {
			severities = parseSeverities(args.Severity)
		}
		qualities := cfg.SoftwareQualities
		if args.Quality != "" {
			qualities = parseSoftwareQualities(args.Quality)
		}

		res, err := fetchIssuesWithOptions(FetchOptions{
			BaseURL:           baseURL,
			ProjectKey:        projectKey,
			Token:             token,
			SoftwareQualities: qualities,
			Severities:        severities,
			IsNewCodePeriod:   !args.Overall,
			Branch:            args.Branch,
			PullRequest:       args.PR,
		})
		if err != nil {
			return mcpToolResult{
				IsError: true,
				Content: []mcpContent{{Type: "text", Text: err.Error()}},
			}
		}

		formatted, err := formatIssuesJSON(res, projectKey)
		if err != nil {
			return mcpToolResult{
				IsError: true,
				Content: []mcpContent{{Type: "text", Text: err.Error()}},
			}
		}
		return mcpToolResult{Content: []mcpContent{{Type: "text", Text: string(formatted)}}}

	case "sonarsweep_explain_rule":
		var args struct {
			Rule     string `json:"rule"`
			RepoPath string `json:"repo_path"`
		}
		if len(rawArgs) > 0 {
			_ = json.Unmarshal(rawArgs, &args)
		}
		if strings.TrimSpace(args.Rule) == "" {
			return mcpToolResult{
				IsError: true,
				Content: []mcpContent{{Type: "text", Text: "Missing required argument: 'rule'"}},
			}
		}

		baseURL, _, _ := resolveSonarContext("", args.RepoPath)
		if baseURL == "" {
			return mcpToolResult{
				IsError: true,
				Content: []mcpContent{{Type: "text", Text: "SonarQube URL is not configured. Run 'sonarsweep --set-url <url>' or add sonar.host.url to sonar-project.properties."}},
			}
		}
		token := resolveToken()
		if token == "" {
			return mcpToolResult{
				IsError: true,
				Content: []mcpContent{{Type: "text", Text: "Authentication token missing. Run 'sonarsweep --set-token <token>' or set USER_TOKEN."}},
			}
		}

		detail, err := fetchRuleDetails(baseURL, token, strings.TrimSpace(args.Rule))
		if err != nil {
			return mcpToolResult{
				IsError: true,
				Content: []mcpContent{{Type: "text", Text: err.Error()}},
			}
		}
		raw, _ := json.MarshalIndent(detail, "", "  ")
		return mcpToolResult{Content: []mcpContent{{Type: "text", Text: string(raw)}}}

	case "sonarsweep_get_coverage":
		var args struct {
			Project  string   `json:"project"`
			Branch   string   `json:"branch"`
			PR       string   `json:"pr"`
			NewCode  bool     `json:"new_code"`
			Limit    *float64 `json:"limit"`
			RepoPath string   `json:"repo_path"`
		}
		if len(rawArgs) > 0 {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return mcpErrorResult(fmt.Sprintf("Invalid arguments: %v", err))
			}
		}
		limit := defaultCoverageFileLimit
		if args.Limit != nil && *args.Limit >= 1 {
			limit = int(*args.Limit)
		}
		if limit > maxCoverageFileLimit {
			limit = maxCoverageFileLimit
		}

		baseURL, projectKey, token, errResult := resolveMCPProjectTarget(args.Project, args.RepoPath)
		if errResult != nil {
			return *errResult
		}
		rep, err := fetchCoverage(CoverageOptions{
			BaseURL:     baseURL,
			ProjectKey:  projectKey,
			Token:       token,
			Branch:      args.Branch,
			PullRequest: args.PR,
			NewCode:     args.NewCode,
			FileLimit:   limit,
		})
		if err != nil {
			return mcpErrorResult(err.Error())
		}
		raw, _ := json.MarshalIndent(rep, "", "  ")
		return mcpToolResult{Content: []mcpContent{{Type: "text", Text: string(raw)}}}

	case "sonarsweep_get_uncovered_lines":
		var args struct {
			File     string `json:"file"`
			Project  string `json:"project"`
			Branch   string `json:"branch"`
			PR       string `json:"pr"`
			NewCode  bool   `json:"new_code"`
			RepoPath string `json:"repo_path"`
		}
		if len(rawArgs) > 0 {
			if err := json.Unmarshal(rawArgs, &args); err != nil {
				return mcpErrorResult(fmt.Sprintf("Invalid arguments: %v", err))
			}
		}
		if strings.TrimSpace(args.File) == "" {
			return mcpErrorResult("Missing required argument: 'file'")
		}
		file, err := repoRelativeFile(args.File, args.RepoPath)
		if err != nil {
			return mcpErrorResult(err.Error() + ", or set repo_path to the repository root")
		}

		baseURL, projectKey, token, errResult := resolveMCPProjectTarget(args.Project, args.RepoPath)
		if errResult != nil {
			return *errResult
		}
		rep, err := fetchUncoveredLines(UncoveredLinesOptions{
			BaseURL:     baseURL,
			ProjectKey:  projectKey,
			Token:       token,
			File:        file,
			Branch:      args.Branch,
			PullRequest: args.PR,
			NewCodeOnly: args.NewCode,
		})
		if err != nil {
			return mcpErrorResult(err.Error())
		}
		raw, _ := json.MarshalIndent(rep, "", "  ")
		return mcpToolResult{Content: []mcpContent{{Type: "text", Text: string(raw)}}}

	default:
		return mcpToolResult{
			IsError: true,
			Content: []mcpContent{{Type: "text", Text: fmt.Sprintf("Unknown tool: %s", name)}},
		}
	}
}

func mcpErrorResult(text string) mcpToolResult {
	return mcpToolResult{IsError: true, Content: []mcpContent{{Type: "text", Text: text}}}
}

// resolveMCPProjectTarget resolves the server URL, project key and token for a
// project-scoped tool call, or returns the error result to send back.
func resolveMCPProjectTarget(project, repoPath string) (baseURL, projectKey, token string, errResult *mcpToolResult) {
	baseURL, projectKey, _ = resolveSonarContext(project, repoPath)
	if baseURL == "" {
		r := mcpErrorResult("SonarQube URL is not configured. Run 'sonarsweep --set-url <url>' or add sonar.host.url to sonar-project.properties.")
		return "", "", "", &r
	}
	if projectKey == "" {
		r := mcpErrorResult("No project key specified or detected. Pass 'project' or add sonar.projectKey to sonar-project.properties.")
		return "", "", "", &r
	}
	token = resolveToken()
	if token == "" {
		r := mcpErrorResult("Authentication token missing. Run 'sonarsweep --set-token <token>' or set USER_TOKEN.")
		return "", "", "", &r
	}
	return baseURL, projectKey, token, nil
}

// repoRelativeFile turns an absolute file path inside repoPath into a
// repository-relative one; other paths are returned unchanged.
func repoRelativeFile(file, repoPath string) (string, error) {
	file = strings.TrimSpace(file)
	if !filepath.IsAbs(file) {
		return file, nil
	}
	if strings.TrimSpace(repoPath) == "" {
		repoPath = "."
	}
	root, err := filepath.Abs(repoPath)
	if err != nil {
		return "", fmt.Errorf("cannot resolve repository path %q: %v", repoPath, err)
	}
	if rel, ok := relativeInside(root, file); ok {
		return rel, nil
	}
	// Retry with symlinks resolved (e.g. /tmp and /private/tmp on macOS).
	if realRoot, err := filepath.EvalSymlinks(root); err == nil {
		if realFile, err := filepath.EvalSymlinks(file); err == nil {
			if rel, ok := relativeInside(realRoot, realFile); ok {
				return rel, nil
			}
		}
	}
	return "", fmt.Errorf("file %q is not inside the repository %q; pass a path relative to the repository root", file, root)
}

func relativeInside(root, file string) (string, bool) {
	rel, err := filepath.Rel(root, file)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

type mcpPromptArgument struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Required    bool   `json:"required"`
}

type mcpPrompt struct {
	Name        string              `json:"name"`
	Description string              `json:"description"`
	Arguments   []mcpPromptArgument `json:"arguments"`
}

var mcpPrompts = []mcpPrompt{
	{
		Name:        "increase_coverage",
		Description: "Raise test coverage reported by SonarQube: read current coverage and the quality gate target, find uncovered lines, and write tests for them.",
		Arguments: []mcpPromptArgument{
			{Name: "target", Description: "Coverage percentage to reach, e.g. 80 (default: the quality gate's coverage threshold)"},
			{Name: "file", Description: "Only cover this repository-relative file (default: the files with the most uncovered lines)"},
			{Name: "project", Description: "SonarQube project key (default: sonar-project.properties, else the first saved project)"},
			{Name: "branch", Description: "Branch to read coverage from"},
			{Name: "pr", Description: "Pull request ID to read coverage from (new code only)"},
			{Name: "repo_path", Description: "Absolute path of the repository root"},
		},
	},
}

func getMCPPrompt(name string, args map[string]interface{}) (map[string]interface{}, bool) {
	if name != "increase_coverage" {
		return nil, false
	}
	// Prompt arguments are strings in MCP, but tolerate clients that send numbers.
	arg := func(k string) string {
		v, ok := args[k]
		if !ok || v == nil {
			return ""
		}
		return strings.TrimSpace(fmt.Sprint(v))
	}
	target := strings.TrimSuffix(arg("target"), "%")
	file := arg("file")
	pr := arg("pr")

	var toolArgs []string
	for _, k := range []string{"project", "branch", "pr", "repo_path"} {
		if v := arg(k); v != "" {
			toolArgs = append(toolArgs, fmt.Sprintf("%s=%q", k, v))
		}
	}
	if pr != "" {
		toolArgs = append(toolArgs, "new_code=true")
	}

	var b strings.Builder
	b.WriteString("Increase the test coverage that SonarQube reports for this repository")
	if target != "" {
		fmt.Fprintf(&b, " to at least %s%%", target)
	}
	if file != "" {
		fmt.Fprintf(&b, ", working only on %s", file)
	}
	b.WriteString(".\n\n")
	if len(toolArgs) > 0 {
		fmt.Fprintf(&b, "Pass these arguments to sonarsweep_get_coverage and sonarsweep_get_uncovered_lines: %s.\n", strings.Join(toolArgs, ", "))
	}
	if arg("repo_path") == "" {
		b.WriteString("If the sonarsweep MCP server may not be running inside the repository, pass repo_path (the repository's absolute path) to sonarsweep_get_coverage and sonarsweep_get_uncovered_lines.\n")
	}
	b.WriteString(`
1. Call sonarsweep_get_coverage to read the current overall and new-code coverage, the coverage conditions of the quality gate, and the files with the most uncovered lines. If it reports no coverage data, stop and explain that the CI analysis must import a coverage report first.
2. Decide the target: `)
	if target != "" {
		fmt.Fprintf(&b, "%s%% coverage, as requested.", target)
	} else if file != "" {
		fmt.Fprintf(&b, "cover as many of the uncovered lines and conditions of %s as can reasonably be tested.", file)
	} else {
		b.WriteString("the threshold of the quality gate's coverage condition (new_coverage applies to new code, coverage to overall code); if there is none, ask the user for a target before writing tests.")
	}
	b.WriteString(`
3. `)
	if file != "" {
		fmt.Fprintf(&b, "Call sonarsweep_get_uncovered_lines with file=%q.", file)
	} else {
		b.WriteString("Work through the listed files, most uncovered lines first. For each file, call sonarsweep_get_uncovered_lines with its 'file' value.")
	}
	b.WriteString(` Read the source around the uncovered ranges and the partially covered conditions, and find the existing tests for that code.
4. Write or extend unit tests that execute the uncovered lines and both outcomes of each partially covered condition. Follow the repository's test framework, file locations and naming. Assert on real behaviour: no tests without assertions, no tests that only call code to raise the number. Do not change production code to make it easier to cover unless the user agrees; skip generated code and trivial code that is not worth testing, and say so.
5. Run the test suite with coverage locally after each file, and fix or remove any test you added that fails. Never leave the suite failing.
6. Stop when the local coverage reaches the target, or when the remaining uncovered lines cannot reasonably be tested. Report the files you covered, the tests you added, local coverage before and after, and what is left uncovered and why.

SonarQube's numbers only change after the CI pipeline runs the tests and the analysis again, so report the local coverage figures as the result and say that SonarQube will update after the next analysis.
`)

	return map[string]interface{}{
		"description": mcpPrompts[0].Description,
		"messages": []map[string]interface{}{
			{
				"role": "user",
				"content": map[string]interface{}{
					"type": "text",
					"text": b.String(),
				},
			},
		},
	}, true
}
