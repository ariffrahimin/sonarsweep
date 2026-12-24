package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var SONAR_URL string

type Issue struct {
	Key             string `json:"key"`
	Rule            string `json:"rule"`
	Severity        string `json:"severity"`
	SoftwareQuality string `json:"-"`
	Component       string `json:"component"`
	Line            int    `json:"line"`
	Message         string `json:"message"`
	Status          string `json:"status"`
	Effort          string `json:"effort"`
	Author          string `json:"author"`
	CreationDate    string `json:"creationDate"`
	Impacts         []struct {
		SoftwareQuality string `json:"softwareQuality"`
		Severity        string `json:"severity"`
	} `json:"impacts"`
}

type FetchOptions struct {
	BaseURL           string
	ProjectKey        string
	Token             string
	SoftwareQualities []string
	Severities        []string
	IsNewCodePeriod   bool
	Branch            string
	PullRequest       string
}

type FetchResult struct {
	Issues    []Issue
	Total     int
	Truncated bool
}

type RuleDetail struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Severity    string `json:"severity,omitempty"`
	Type        string `json:"type,omitempty"`
	Description string `json:"description"`
}

func stripHTML(input string) string {
	var b strings.Builder
	inTag := false
	for _, r := range input {
		switch r {
		case '<':
			inTag = true
		case '>':
			if inTag {
				inTag = false
			}
		default:
			if !inTag {
				b.WriteRune(r)
			}
		}
	}
	replacer := strings.NewReplacer(
		"&lt;", "<",
		"&gt;", ">",
		"&amp;", "&",
		"&quot;", `"`,
		"&#39;", "'",
		"&nbsp;", " ",
	)
	return strings.TrimSpace(replacer.Replace(b.String()))
}

func fetchRuleDetails(baseURL, token, ruleKey string) (RuleDetail, error) {
	if baseURL == "" {
		baseURL = SONAR_URL
	}
	client := &http.Client{Timeout: 15 * time.Second}
	req, err := http.NewRequest("GET", fmt.Sprintf("%s/api/rules/show", strings.TrimRight(baseURL, "/")), nil)
	if err != nil {
		return RuleDetail{}, err
	}
	q := req.URL.Query()
	q.Add("key", ruleKey)
	req.URL.RawQuery = q.Encode()
	req.SetBasicAuth(token, "")

	resp, err := client.Do(req)
	if err != nil {
		return RuleDetail{}, fmt.Errorf("network or connection issue: %w", err)
	}
	defer resp.Body.Close()

	var payload struct {
		Rule struct {
			Key                 string `json:"key"`
			Name                string `json:"name"`
			Severity            string `json:"severity"`
			Type                string `json:"type"`
			MdDesc              string `json:"mdDesc"`
			HtmlDesc            string `json:"htmlDesc"`
			DescriptionSections []struct {
				Key     string `json:"key"`
				Content string `json:"content"`
			} `json:"descriptionSections"`
		} `json:"rule"`
		Errors []struct {
			Msg string `json:"msg"`
		} `json:"errors"`
	}

	body, readErr := io.ReadAll(resp.Body)
	if readErr != nil {
		return RuleDetail{}, fmt.Errorf("failed to read rule response: %w", readErr)
	}

	if resp.StatusCode != http.StatusOK {
		_ = json.Unmarshal(body, &payload)
		errMsg := resp.Status
		if len(payload.Errors) > 0 {
			errMsg = payload.Errors[0].Msg
		}
		if resp.StatusCode == http.StatusUnauthorized {
			errMsg += "\nTip: This might be an invalid token or lack of permissions."
		}
		return RuleDetail{}, fmt.Errorf("failed to fetch rule %q (Status Code: %d): %s", ruleKey, resp.StatusCode, errMsg)
	}

	if err := json.Unmarshal(body, &payload); err != nil {
		return RuleDetail{}, fmt.Errorf("failed to decode rule response: %w", err)
	}

	var sections []string
	for _, sec := range payload.Rule.DescriptionSections {
		cleaned := stripHTML(sec.Content)
		if cleaned != "" {
			sections = append(sections, fmt.Sprintf("[%s]\n%s", sec.Key, cleaned))
		}
	}
	desc := strings.Join(sections, "\n\n")
	if desc == "" {
		if payload.Rule.MdDesc != "" {
			desc = stripHTML(payload.Rule.MdDesc)
		} else {
			desc = stripHTML(payload.Rule.HtmlDesc)
		}
	}

	return RuleDetail{
		Key:         payload.Rule.Key,
		Name:        payload.Rule.Name,
		Severity:    payload.Rule.Severity,
		Type:        payload.Rule.Type,
		Description: desc,
	}, nil
}

type Paging struct {
	Total int `json:"total"`
}

type Response struct {
	Issues []Issue `json:"issues"`
	Paging Paging  `json:"paging"`
	Errors []struct {
		Msg string `json:"msg"`
	} `json:"errors"`
}

func isValidURL(s string) bool {
	s = strings.TrimRight(s, "/")
	if s == "" {
		return false
	}

	u, err := url.Parse(s)
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	if u.Host == "" {
		return false
	}
	return true
}

func normalizeProjectKey(input string) string {
	s := strings.TrimSpace(input)
	if s == "" {
		return ""
	}
	if strings.Contains(s, "?") || strings.Contains(s, "://") {
		if u, err := url.Parse(s); err == nil {
			if id := strings.TrimSpace(u.Query().Get("id")); id != "" {
				return id
			}
		}
	}
	return s
}

// The oldest SonarQube server that knows every /api/issues/search parameter
// used here: components and impactSeverities came in 10.2, issueStatuses in 10.4.
const (
	minServerMajor = 10
	minServerMinor = 4
)

var serverVersionPattern = regexp.MustCompile(`^(\d+)\.(\d+)(?:[.-][0-9A-Za-z.-]*)?$`)

// parseServerVersion reads major and minor from an /api/server/version body such
// as "9.9.8.100196" or "2025.1.0.102418". ok is false for anything else.
func parseServerVersion(body string) (major, minor int, ok bool) {
	m := serverVersionPattern.FindStringSubmatch(strings.TrimSpace(body))
	if m == nil {
		return 0, 0, false
	}
	major, majorErr := strconv.Atoi(m[1])
	minor, minorErr := strconv.Atoi(m[2])
	if majorErr != nil || minorErr != nil {
		return 0, 0, false
	}
	return major, minor, true
}

func isSupportedServerVersion(major, minor int) bool {
	return major > minServerMajor || (major == minServerMajor && minor >= minServerMinor)
}

func isSonarQubeCloud(baseURL string) bool {
	u, err := url.Parse(baseURL)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, cloud := range []string{"sonarcloud.io", "sonarqube.us"} {
		if host == cloud || strings.HasSuffix(host, "."+cloud) {
			return true
		}
	}
	return false
}

// checkServerVersion rejects servers that are too old for /api/issues/search as
// used here. They silently ignore the parameters they do not know, including the
// project filter, and so return issues of other projects. When the version cannot
// be determined it returns nil: the issues request reports real connection or
// auth errors itself.
func checkServerVersion(client *http.Client, baseURL, token string) error {
	// SonarQube Cloud is always current but reports an old version (8.0.0.x).
	if isSonarQubeCloud(baseURL) {
		return nil
	}

	req, err := http.NewRequest("GET", strings.TrimRight(baseURL, "/")+"/api/server/version", nil)
	if err != nil {
		return nil
	}
	req.SetBasicAuth(token, "")

	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	// A version is a few bytes; the limit only guards against a large HTML page.
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1024))
	if err != nil {
		return nil
	}

	major, minor, ok := parseServerVersion(string(body))
	if !ok || isSupportedServerVersion(major, minor) {
		return nil
	}
	return fmt.Errorf("SonarQube server version %s is not supported: fetching issues requires SonarQube %d.%d or newer",
		strings.TrimSpace(string(body)), minServerMajor, minServerMinor)
}

func fetchIssues(projectKey, token string, softwareQualities, severities []string, isNewCodePeriod bool) ([]Issue, error) {
	res, err := fetchIssuesWithOptions(FetchOptions{
		BaseURL:           SONAR_URL,
		ProjectKey:        projectKey,
		Token:             token,
		SoftwareQualities: softwareQualities,
		Severities:        severities,
		IsNewCodePeriod:   isNewCodePeriod,
	})
	if err != nil {
		return nil, err
	}
	return res.Issues, nil
}

func fetchIssuesWithOptions(opts FetchOptions) (FetchResult, error) {
	opts.ProjectKey = normalizeProjectKey(opts.ProjectKey)
	var allIssues []Issue
	var total int
	client := &http.Client{Timeout: 15 * time.Second}

	baseURL := opts.BaseURL
	if baseURL == "" {
		baseURL = SONAR_URL
	}

	severities := opts.Severities
	if len(severities) == 0 {
		severities = []string{"BLOCKER", "HIGH", "MEDIUM", "LOW"}
	}

	if err := checkServerVersion(client, baseURL, opts.Token); err != nil {
		return FetchResult{}, err
	}

	p := 1
	ps := 500

	for {
		req, err := http.NewRequest("GET", fmt.Sprintf("%s/api/issues/search", baseURL), nil)
		if err != nil {
			return FetchResult{}, err
		}

		q := req.URL.Query()
		q.Add("components", opts.ProjectKey)
		q.Add("issueStatuses", "OPEN,CONFIRMED")
		q.Add("impactSeverities", strings.Join(severities, ","))
		q.Add("impactSoftwareQualities", strings.Join(opts.SoftwareQualities, ","))
		if opts.IsNewCodePeriod {
			q.Add("inNewCodePeriod", "true")
		}
		if opts.Branch != "" {
			q.Add("branch", opts.Branch)
		}
		if opts.PullRequest != "" {
			q.Add("pullRequest", opts.PullRequest)
		}
		q.Add("p", strconv.Itoa(p))
		q.Add("ps", strconv.Itoa(ps))
		req.URL.RawQuery = q.Encode()

		req.SetBasicAuth(opts.Token, "")

		resp, err := client.Do(req)
		if err != nil {
			return FetchResult{}, fmt.Errorf("network or connection issue: %w", err)
		}

		body, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		if readErr != nil {
			return FetchResult{}, fmt.Errorf("failed to read response: %w", readErr)
		}

		var data Response
		if resp.StatusCode != http.StatusOK {
			_ = json.Unmarshal(body, &data)
			errMsg := resp.Status
			if len(data.Errors) > 0 {
				errMsg = data.Errors[0].Msg
			}
			if resp.StatusCode == http.StatusUnauthorized {
				errMsg += "\nTip: This might be an invalid token or lack of permissions."
			}
			return FetchResult{}, fmt.Errorf("failed to fetch issues (Status Code: %d)\nDetails: %s", resp.StatusCode, errMsg)
		}

		if err := json.Unmarshal(body, &data); err != nil {
			return FetchResult{}, fmt.Errorf("failed to decode response: %w", err)
		}

		total = data.Paging.Total
		allIssues = append(allIssues, data.Issues...)

		if len(data.Issues) == 0 || len(allIssues) >= data.Paging.Total || (p+1)*ps > 10000 {
			break
		}
		p++
	}

	severityRank := map[string]int{
		"INFO":    1,
		"LOW":     2,
		"MEDIUM":  3,
		"HIGH":    4,
		"BLOCKER": 5,
	}

	// SonarQube returns an issue when ANY of its impacts matches the requested
	// severities, so an issue can carry other, higher impacts that were not asked
	// for. Pick the highest impact that matches both the requested qualities and
	// severities; only fall back to quality-only matching when none does.
	wantSeverity := make(map[string]bool, len(severities))
	for _, s := range severities {
		wantSeverity[s] = true
	}
	wantQuality := make(map[string]bool, len(opts.SoftwareQualities))
	for _, sq := range opts.SoftwareQualities {
		wantQuality[sq] = true
	}

	pickImpact := func(issue Issue, requireSeverity bool) (string, string) {
		bestSeverity, bestQuality, bestRank := "", "", 0
		for _, impact := range issue.Impacts {
			if !wantQuality[impact.SoftwareQuality] {
				continue
			}
			if requireSeverity && !wantSeverity[impact.Severity] {
				continue
			}
			if rank := severityRank[impact.Severity]; rank > bestRank {
				bestRank = rank
				bestSeverity = impact.Severity
				bestQuality = impact.SoftwareQuality
			}
		}
		return bestSeverity, bestQuality
	}

	for i := range allIssues {
		bestSeverity, bestQuality := pickImpact(allIssues[i], true)
		if bestSeverity == "" {
			bestSeverity, bestQuality = pickImpact(allIssues[i], false)
		}
		if bestSeverity != "" {
			allIssues[i].Severity = bestSeverity
			allIssues[i].SoftwareQuality = bestQuality
		} else if allIssues[i].Severity == "" {
			allIssues[i].Severity = "LOW"
		}
	}

	return FetchResult{
		Issues:    allIssues,
		Total:     total,
		Truncated: total > 10000,
	}, nil
}
