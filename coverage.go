package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
)

const (
	defaultCoverageFileLimit = 10
	maxCoverageFileLimit     = 500
)

// CoverageMetrics holds coverage measures. A nil field means SonarQube
// returned no value for that metric, which is different from 0.
type CoverageMetrics struct {
	Coverage            *float64 `json:"coverage,omitempty"`
	LineCoverage        *float64 `json:"line_coverage,omitempty"`
	BranchCoverage      *float64 `json:"branch_coverage,omitempty"`
	LinesToCover        *int     `json:"lines_to_cover,omitempty"`
	UncoveredLines      *int     `json:"uncovered_lines,omitempty"`
	ConditionsToCover   *int     `json:"conditions_to_cover,omitempty"`
	UncoveredConditions *int     `json:"uncovered_conditions,omitempty"`
}

func (c CoverageMetrics) hasData() bool {
	return c.Coverage != nil || c.LineCoverage != nil || c.BranchCoverage != nil ||
		c.LinesToCover != nil || c.UncoveredLines != nil ||
		c.ConditionsToCover != nil || c.UncoveredConditions != nil
}

type CoverageGateCondition struct {
	Metric     string `json:"metric"`
	Comparator string `json:"comparator"`
	Threshold  string `json:"threshold"`
	Actual     string `json:"actual,omitempty"`
	Status     string `json:"status"`
}

type CoverageGate struct {
	Status     string                  `json:"status"`
	Conditions []CoverageGateCondition `json:"conditions"`
}

type FileCoverage struct {
	File                string   `json:"file"`
	Coverage            *float64 `json:"coverage,omitempty"`
	UncoveredLines      int      `json:"uncovered_lines"`
	UncoveredConditions *int     `json:"uncovered_conditions,omitempty"`
	LinesToCover        *int     `json:"lines_to_cover,omitempty"`
}

type CoverageReport struct {
	Project       string           `json:"project"`
	Branch        string           `json:"branch,omitempty"`
	PullRequest   string           `json:"pull_request,omitempty"`
	Overall       *CoverageMetrics `json:"overall"`
	NewCode       *CoverageMetrics `json:"new_code"`
	QualityGate   *CoverageGate    `json:"quality_gate,omitempty"`
	FilesRankedBy string           `json:"files_ranked_by,omitempty"`
	Files         []FileCoverage   `json:"files,omitempty"`
	Note          string           `json:"note,omitempty"`
}

type CoverageOptions struct {
	BaseURL     string
	ProjectKey  string
	Token       string
	Branch      string
	PullRequest string
	// NewCode ranks files by uncovered lines in the new code period instead of
	// overall. Pull requests only carry new-code measures, so it is implied
	// when PullRequest is set.
	NewCode bool
	// FileLimit is how many files to list, most uncovered lines first.
	// 0 lists none.
	FileLimit int
}

type PartiallyCoveredLine struct {
	Line              int `json:"line"`
	Conditions        int `json:"conditions"`
	CoveredConditions int `json:"covered_conditions"`
}

type UncoveredLinesReport struct {
	Project               string                 `json:"project"`
	File                  string                 `json:"file"`
	Branch                string                 `json:"branch,omitempty"`
	PullRequest           string                 `json:"pull_request,omitempty"`
	NewCodeOnly           bool                   `json:"new_code_only"`
	LinesToCover          int                    `json:"lines_to_cover"`
	CoveredLines          int                    `json:"covered_lines"`
	UncoveredLines        []int                  `json:"uncovered_lines"`
	UncoveredRanges       []string               `json:"uncovered_ranges"`
	PartiallyCoveredLines []PartiallyCoveredLine `json:"partially_covered_lines"`
	Note                  string                 `json:"note,omitempty"`
}

type UncoveredLinesOptions struct {
	BaseURL     string
	ProjectKey  string
	Token       string
	File        string
	Branch      string
	PullRequest string
	NewCodeOnly bool
}

var overallCoverageMetricKeys = []string{
	"coverage", "line_coverage", "branch_coverage",
	"lines_to_cover", "uncovered_lines",
	"conditions_to_cover", "uncovered_conditions",
}

var newCoverageMetricKeys = []string{
	"new_coverage", "new_line_coverage", "new_branch_coverage",
	"new_lines_to_cover", "new_uncovered_lines",
	"new_conditions_to_cover", "new_uncovered_conditions",
}

type sonarMeasure struct {
	Metric string `json:"metric"`
	Value  string `json:"value"`
	Period *struct {
		Value string `json:"value"`
	} `json:"period"`
	Periods []struct {
		Value string `json:"value"`
	} `json:"periods"`
}

// measureValue returns the measure's value. New-code metrics carry it in
// "period" (or "periods" on older servers) instead of "value".
func measureValue(m sonarMeasure) (string, bool) {
	if m.Value != "" {
		return m.Value, true
	}
	if m.Period != nil && m.Period.Value != "" {
		return m.Period.Value, true
	}
	if len(m.Periods) > 0 && m.Periods[0].Value != "" {
		return m.Periods[0].Value, true
	}
	return "", false
}

func measureFloat(measures map[string]string, key string) *float64 {
	raw, ok := measures[key]
	if !ok {
		return nil
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return nil
	}
	return &v
}

func measureInt(measures map[string]string, key string) *int {
	f := measureFloat(measures, key)
	if f == nil {
		return nil
	}
	v := int(*f)
	return &v
}

func measuresByMetric(list []sonarMeasure) map[string]string {
	out := make(map[string]string, len(list))
	for _, m := range list {
		if v, ok := measureValue(m); ok {
			out[m.Metric] = v
		}
	}
	return out
}

// coverageMetricsFrom reads the metrics named by keys, which must follow the
// order of overallCoverageMetricKeys.
func coverageMetricsFrom(measures map[string]string, keys []string) *CoverageMetrics {
	c := CoverageMetrics{
		Coverage:            measureFloat(measures, keys[0]),
		LineCoverage:        measureFloat(measures, keys[1]),
		BranchCoverage:      measureFloat(measures, keys[2]),
		LinesToCover:        measureInt(measures, keys[3]),
		UncoveredLines:      measureInt(measures, keys[4]),
		ConditionsToCover:   measureInt(measures, keys[5]),
		UncoveredConditions: measureInt(measures, keys[6]),
	}
	if !c.hasData() {
		return nil
	}
	return &c
}

// sonarGet sends an authenticated GET request to the SonarQube Web API and
// decodes the JSON response into out.
func sonarGet(baseURL, token, path string, params url.Values, out interface{}) error {
	if baseURL == "" {
		baseURL = SONAR_URL
	}
	client := &http.Client{Timeout: 15 * time.Second}
	endpoint := strings.TrimRight(baseURL, "/") + path
	req, err := http.NewRequest("GET", endpoint, nil)
	if err != nil {
		return err
	}
	req.URL.RawQuery = params.Encode()
	req.SetBasicAuth(token, "")

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("network or connection issue: %w", err)
	}
	body, readErr := io.ReadAll(resp.Body)
	resp.Body.Close()
	if readErr != nil {
		return fmt.Errorf("failed to read response from %s: %w", path, readErr)
	}

	if resp.StatusCode != http.StatusOK {
		var errPayload struct {
			Errors []struct {
				Msg string `json:"msg"`
			} `json:"errors"`
		}
		_ = json.Unmarshal(body, &errPayload)
		errMsg := resp.Status
		if len(errPayload.Errors) > 0 {
			errMsg = errPayload.Errors[0].Msg
		}
		if resp.StatusCode == http.StatusUnauthorized {
			errMsg += "\nTip: This might be an invalid token or lack of permissions."
		}
		return fmt.Errorf("request to %s failed (Status Code: %d)\nDetails: %s", path, resp.StatusCode, errMsg)
	}

	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("failed to decode response from %s: %w", path, err)
	}
	return nil
}

func branchParams(projectKeyParam, projectKey, branch, pullRequest string) url.Values {
	q := url.Values{}
	q.Set(projectKeyParam, projectKey)
	if branch != "" {
		q.Set("branch", branch)
	}
	if pullRequest != "" {
		q.Set("pullRequest", pullRequest)
	}
	return q
}

func isCoverageMetric(metric string) bool {
	return strings.Contains(metric, "coverage") || strings.Contains(metric, "uncovered") ||
		strings.Contains(metric, "lines_to_cover") || strings.Contains(metric, "conditions_to_cover")
}

// fetchCoverageGate returns the coverage conditions of the project's quality
// gate, or nil when the gate has none.
func fetchCoverageGate(baseURL, token, projectKey, branch, pullRequest string) (*CoverageGate, error) {
	var payload struct {
		ProjectStatus struct {
			Status     string `json:"status"`
			Conditions []struct {
				Status         string `json:"status"`
				MetricKey      string `json:"metricKey"`
				Comparator     string `json:"comparator"`
				ErrorThreshold string `json:"errorThreshold"`
				ActualValue    string `json:"actualValue"`
			} `json:"conditions"`
		} `json:"projectStatus"`
	}
	q := branchParams("projectKey", projectKey, branch, pullRequest)
	if err := sonarGet(baseURL, token, "/api/qualitygates/project_status", q, &payload); err != nil {
		return nil, err
	}
	gate := CoverageGate{Status: payload.ProjectStatus.Status}
	for _, c := range payload.ProjectStatus.Conditions {
		if !isCoverageMetric(c.MetricKey) {
			continue
		}
		gate.Conditions = append(gate.Conditions, CoverageGateCondition{
			Metric:     c.MetricKey,
			Comparator: c.Comparator,
			Threshold:  c.ErrorThreshold,
			Actual:     c.ActualValue,
			Status:     c.Status,
		})
	}
	if len(gate.Conditions) == 0 {
		return nil, nil
	}
	return &gate, nil
}

func fetchCoverage(opts CoverageOptions) (CoverageReport, error) {
	opts.ProjectKey = normalizeProjectKey(opts.ProjectKey)
	newCode := opts.NewCode || opts.PullRequest != ""

	report := CoverageReport{
		Project:     opts.ProjectKey,
		Branch:      opts.Branch,
		PullRequest: opts.PullRequest,
	}

	var component struct {
		Component struct {
			Measures []sonarMeasure `json:"measures"`
		} `json:"component"`
	}
	q := branchParams("component", opts.ProjectKey, opts.Branch, opts.PullRequest)
	q.Set("metricKeys", strings.Join(append(append([]string{}, overallCoverageMetricKeys...), newCoverageMetricKeys...), ","))
	if err := sonarGet(opts.BaseURL, opts.Token, "/api/measures/component", q, &component); err != nil {
		return CoverageReport{}, fmt.Errorf("failed to fetch coverage: %w", err)
	}
	measures := measuresByMetric(component.Component.Measures)
	report.Overall = coverageMetricsFrom(measures, overallCoverageMetricKeys)
	report.NewCode = coverageMetricsFrom(measures, newCoverageMetricKeys)

	// The quality gate only adds the coverage target; coverage is still
	// reported when it cannot be read (e.g. missing permission).
	if gate, err := fetchCoverageGate(opts.BaseURL, opts.Token, opts.ProjectKey, opts.Branch, opts.PullRequest); err == nil {
		report.QualityGate = gate
	} else {
		debug("quality gate status unavailable for %s: %v", opts.ProjectKey, err)
	}

	if report.Overall == nil && report.NewCode == nil {
		report.Note = "SonarQube has no coverage data for this project. Make sure the CI analysis imports a test coverage report (for example sonar.go.coverage.reportPaths, sonar.javascript.lcov.reportPaths, sonar.python.coverage.reportPaths or sonar.coverage.jacoco.xmlReportPaths)."
		return report, nil
	}

	if opts.FileLimit > 0 {
		files, rankedBy, err := fetchFilesByUncoveredLines(opts, newCode)
		if err != nil {
			return CoverageReport{}, err
		}
		report.Files = files
		report.FilesRankedBy = rankedBy
	}
	return report, nil
}

// fetchFilesByUncoveredLines lists files with uncovered lines, most first.
func fetchFilesByUncoveredLines(opts CoverageOptions, newCode bool) ([]FileCoverage, string, error) {
	limit := opts.FileLimit
	if limit > maxCoverageFileLimit {
		limit = maxCoverageFileLimit
	}

	keys := overallCoverageMetricKeys
	if newCode {
		keys = newCoverageMetricKeys
	}
	coverageKey, linesToCoverKey, uncoveredLinesKey, uncoveredConditionsKey := keys[0], keys[3], keys[4], keys[6]

	q := branchParams("component", opts.ProjectKey, opts.Branch, opts.PullRequest)
	q.Set("metricKeys", strings.Join([]string{coverageKey, linesToCoverKey, uncoveredLinesKey, uncoveredConditionsKey}, ","))
	q.Set("qualifiers", "FIL")
	q.Set("strategy", "leaves")
	q.Set("metricSort", uncoveredLinesKey)
	q.Set("metricSortFilter", "withMeasuresOnly")
	q.Set("asc", "false")
	q.Set("ps", strconv.Itoa(limit))
	q.Set("p", "1")
	if newCode {
		q.Set("s", "metricPeriod")
		q.Set("metricPeriodSort", "1")
	} else {
		q.Set("s", "metric")
	}

	var tree struct {
		Components []struct {
			Key      string         `json:"key"`
			Path     string         `json:"path"`
			Measures []sonarMeasure `json:"measures"`
		} `json:"components"`
	}
	if err := sonarGet(opts.BaseURL, opts.Token, "/api/measures/component_tree", q, &tree); err != nil {
		return nil, "", fmt.Errorf("failed to fetch file coverage: %w", err)
	}

	prefix := opts.ProjectKey + ":"
	files := make([]FileCoverage, 0, len(tree.Components))
	for _, c := range tree.Components {
		m := measuresByMetric(c.Measures)
		uncovered := measureInt(m, uncoveredLinesKey)
		if uncovered == nil || *uncovered <= 0 {
			continue
		}
		file := c.Path
		if file == "" {
			file = strings.TrimPrefix(c.Key, prefix)
		}
		files = append(files, FileCoverage{
			File:                file,
			Coverage:            measureFloat(m, coverageKey),
			UncoveredLines:      *uncovered,
			UncoveredConditions: measureInt(m, uncoveredConditionsKey),
			LinesToCover:        measureInt(m, linesToCoverKey),
		})
	}
	// Keep the server's order but make it deterministic for equal counts.
	sort.SliceStable(files, func(i, j int) bool {
		return files[i].UncoveredLines > files[j].UncoveredLines
	})
	if len(files) > limit {
		files = files[:limit]
	}
	return files, uncoveredLinesKey, nil
}

// normalizeSonarFilePath turns a repository-relative path into the form
// SonarQube uses in component keys.
func normalizeSonarFilePath(projectKey, file string) string {
	f := strings.TrimSpace(file)
	f = strings.TrimPrefix(f, projectKey+":")
	f = strings.ReplaceAll(f, "\\", "/")
	for strings.HasPrefix(f, "./") {
		f = strings.TrimPrefix(f, "./")
	}
	return f
}

func fetchUncoveredLines(opts UncoveredLinesOptions) (UncoveredLinesReport, error) {
	opts.ProjectKey = normalizeProjectKey(opts.ProjectKey)
	file := normalizeSonarFilePath(opts.ProjectKey, opts.File)
	if file == "" {
		return UncoveredLinesReport{}, fmt.Errorf("file path is empty")
	}

	var payload struct {
		Sources []struct {
			Line              int   `json:"line"`
			LineHits          *int  `json:"lineHits"`
			Conditions        *int  `json:"conditions"`
			CoveredConditions *int  `json:"coveredConditions"`
			IsNew             *bool `json:"isNew"`
		} `json:"sources"`
	}
	q := branchParams("key", opts.ProjectKey+":"+file, opts.Branch, opts.PullRequest)
	if err := sonarGet(opts.BaseURL, opts.Token, "/api/sources/lines", q, &payload); err != nil {
		return UncoveredLinesReport{}, fmt.Errorf("failed to fetch line coverage for %q: %w", file, err)
	}

	report := UncoveredLinesReport{
		Project:               opts.ProjectKey,
		File:                  file,
		Branch:                opts.Branch,
		PullRequest:           opts.PullRequest,
		NewCodeOnly:           opts.NewCodeOnly,
		UncoveredLines:        []int{},
		UncoveredRanges:       []string{},
		PartiallyCoveredLines: []PartiallyCoveredLine{},
	}

	sawIsNew := false
	for _, src := range payload.Sources {
		if src.IsNew != nil {
			sawIsNew = true
		}
		if opts.NewCodeOnly && (src.IsNew == nil || !*src.IsNew) {
			continue
		}
		if src.LineHits == nil {
			continue
		}
		report.LinesToCover++
		if *src.LineHits == 0 {
			report.UncoveredLines = append(report.UncoveredLines, src.Line)
			continue
		}
		report.CoveredLines++
		if src.Conditions != nil && *src.Conditions > 0 {
			covered := 0
			if src.CoveredConditions != nil {
				covered = *src.CoveredConditions
			}
			if covered < *src.Conditions {
				report.PartiallyCoveredLines = append(report.PartiallyCoveredLines, PartiallyCoveredLine{
					Line:              src.Line,
					Conditions:        *src.Conditions,
					CoveredConditions: covered,
				})
			}
		}
	}
	report.UncoveredRanges = lineRanges(report.UncoveredLines)

	switch {
	case opts.NewCodeOnly && !sawIsNew && len(payload.Sources) > 0:
		report.Note = "This SonarQube server does not mark new lines, so no new-code lines could be selected. Retry without new_code to see all uncovered lines."
	case report.LinesToCover == 0:
		report.Note = "SonarQube has no line coverage for this file: it has no executable lines, is excluded from coverage (sonar.coverage.exclusions), or the analysis did not import a coverage report that includes it."
	}
	return report, nil
}

// lineRanges compresses sorted line numbers into "a-b" ranges.
func lineRanges(lines []int) []string {
	ranges := []string{}
	for i := 0; i < len(lines); {
		j := i
		for j+1 < len(lines) && lines[j+1] == lines[j]+1 {
			j++
		}
		if i == j {
			ranges = append(ranges, strconv.Itoa(lines[i]))
		} else {
			ranges = append(ranges, fmt.Sprintf("%d-%d", lines[i], lines[j]))
		}
		i = j + 1
	}
	return ranges
}

func formatPercent(v *float64) string {
	if v == nil {
		return "-"
	}
	return strconv.FormatFloat(*v, 'f', 1, 64) + "%"
}

func formatCountOf(part, whole *int) string {
	switch {
	case part == nil && whole == nil:
		return "-"
	case whole == nil:
		return strconv.Itoa(*part)
	case part == nil:
		return "? / " + strconv.Itoa(*whole)
	default:
		return fmt.Sprintf("%d / %d", *part, *whole)
	}
}

// coverageSummaryRows returns rows of metric name, overall value and new code value.
func coverageSummaryRows(rep CoverageReport) [][]string {
	overall := CoverageMetrics{}
	if rep.Overall != nil {
		overall = *rep.Overall
	}
	newCode := CoverageMetrics{}
	if rep.NewCode != nil {
		newCode = *rep.NewCode
	}
	return [][]string{
		{"Coverage", formatPercent(overall.Coverage), formatPercent(newCode.Coverage)},
		{"Line coverage", formatPercent(overall.LineCoverage), formatPercent(newCode.LineCoverage)},
		{"Condition coverage", formatPercent(overall.BranchCoverage), formatPercent(newCode.BranchCoverage)},
		{"Uncovered lines", formatCountOf(overall.UncoveredLines, overall.LinesToCover), formatCountOf(newCode.UncoveredLines, newCode.LinesToCover)},
		{"Uncovered conditions", formatCountOf(overall.UncoveredConditions, overall.ConditionsToCover), formatCountOf(newCode.UncoveredConditions, newCode.ConditionsToCover)},
	}
}

func formatGateCondition(c CoverageGateCondition) string {
	op := c.Comparator
	switch c.Comparator {
	case "LT":
		op = "must be >="
	case "GT":
		op = "must be <="
	}
	actual := c.Actual
	if actual == "" {
		actual = "no value"
	}
	return fmt.Sprintf("%s: %s (%s %s) %s", c.Metric, actual, op, c.Threshold, c.Status)
}

func formatCoverageText(rep CoverageReport) string {
	var b strings.Builder
	target := rep.Project
	if rep.Branch != "" {
		target += " (branch: " + rep.Branch + ")"
	}
	if rep.PullRequest != "" {
		target += " (pull request: " + rep.PullRequest + ")"
	}
	fmt.Fprintf(&b, "Coverage for project: %s\n\n", target)

	if rep.Overall == nil && rep.NewCode == nil {
		b.WriteString(rep.Note)
		b.WriteString("\n")
		return b.String()
	}

	tw := tabwriter.NewWriter(&b, 0, 0, 3, ' ', 0)
	fmt.Fprintln(tw, "Metric\tOverall\tNew Code")
	for _, row := range coverageSummaryRows(rep) {
		fmt.Fprintf(tw, "%s\t%s\t%s\n", row[0], row[1], row[2])
	}
	tw.Flush()

	if rep.QualityGate != nil {
		fmt.Fprintf(&b, "\nQuality gate coverage conditions (gate status: %s):\n", rep.QualityGate.Status)
		for _, c := range rep.QualityGate.Conditions {
			fmt.Fprintf(&b, "  %s\n", formatGateCondition(c))
		}
	}

	if rep.FilesRankedBy != "" {
		scope := "overall code"
		if strings.HasPrefix(rep.FilesRankedBy, "new_") {
			scope = "new code"
		}
		if len(rep.Files) == 0 {
			fmt.Fprintf(&b, "\nNo files with uncovered lines in %s.\n", scope)
		} else {
			fmt.Fprintf(&b, "\nFiles with the most uncovered lines (%s):\n", scope)
			tw = tabwriter.NewWriter(&b, 0, 0, 3, ' ', 0)
			fmt.Fprintln(tw, "  Uncovered lines\tCoverage\tFile")
			for _, f := range rep.Files {
				fmt.Fprintf(tw, "  %d\t%s\t%s\n", f.UncoveredLines, formatPercent(f.Coverage), f.File)
			}
			tw.Flush()
		}
	}
	return b.String()
}

func formatUncoveredLinesText(rep UncoveredLinesReport) string {
	var b strings.Builder
	scope := ""
	if rep.NewCodeOnly {
		scope = " (new code only)"
	}
	fmt.Fprintf(&b, "Line coverage for %s%s\n", rep.File, scope)
	if rep.Note != "" {
		fmt.Fprintf(&b, "\n%s\n", rep.Note)
		if rep.LinesToCover == 0 {
			return b.String()
		}
	}
	fmt.Fprintf(&b, "\nLines to cover: %d, covered: %d, uncovered: %d\n", rep.LinesToCover, rep.CoveredLines, len(rep.UncoveredLines))
	if len(rep.UncoveredRanges) > 0 {
		fmt.Fprintf(&b, "Uncovered lines: %s\n", strings.Join(rep.UncoveredRanges, ", "))
	}
	if len(rep.PartiallyCoveredLines) > 0 {
		b.WriteString("Partially covered conditions:\n")
		for _, p := range rep.PartiallyCoveredLines {
			fmt.Fprintf(&b, "  line %d: %d of %d conditions covered\n", p.Line, p.CoveredConditions, p.Conditions)
		}
	}
	return b.String()
}
