package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// fakeCoverageServer serves the SonarQube endpoints used for coverage and
// records the query of each request by path.
type fakeCoverageServer struct {
	mu       sync.Mutex
	queries  map[string]url.Values
	auth     map[string]string
	handlers map[string]func(w http.ResponseWriter, r *http.Request)
}

func newFakeCoverageServer(t *testing.T, handlers map[string]func(w http.ResponseWriter, r *http.Request)) (*httptest.Server, *fakeCoverageServer) {
	t.Helper()
	f := &fakeCoverageServer{queries: map[string]url.Values{}, auth: map[string]string{}, handlers: handlers}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.queries[r.URL.Path] = r.URL.Query()
		user, _, _ := r.BasicAuth()
		f.auth[r.URL.Path] = user
		f.mu.Unlock()
		h, ok := f.handlers[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		h(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, f
}

func (f *fakeCoverageServer) query(path string) url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.queries[path]
}

func writeJSON(body string) func(w http.ResponseWriter, r *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) }
}

const measuresBody = `{"component":{"key":"proj","measures":[
	{"metric":"coverage","value":"85.4"},
	{"metric":"line_coverage","value":"88.0"},
	{"metric":"branch_coverage","value":"70.5"},
	{"metric":"lines_to_cover","value":"800"},
	{"metric":"uncovered_lines","value":"96"},
	{"metric":"conditions_to_cover","value":"200"},
	{"metric":"uncovered_conditions","value":"59"},
	{"metric":"new_coverage","period":{"index":1,"value":"72.3"}},
	{"metric":"new_lines_to_cover","periods":[{"index":1,"value":"50"}]},
	{"metric":"new_uncovered_lines","period":{"index":1,"value":"14"}}
]}}`

const gateBody = `{"projectStatus":{"status":"ERROR","conditions":[
	{"status":"ERROR","metricKey":"new_coverage","comparator":"LT","errorThreshold":"80","actualValue":"72.3"},
	{"status":"OK","metricKey":"new_violations","comparator":"GT","errorThreshold":"0","actualValue":"0"}
]}}`

func TestFetchCoverage_ParsesOverallNewCodeGateAndFiles(t *testing.T) {
	srv, fake := newFakeCoverageServer(t, map[string]func(w http.ResponseWriter, r *http.Request){
		"/api/measures/component":          writeJSON(measuresBody),
		"/api/qualitygates/project_status": writeJSON(gateBody),
		"/api/measures/component_tree": writeJSON(`{"paging":{"total":3},"components":[
			{"key":"proj:src/a.go","path":"src/a.go","measures":[{"metric":"uncovered_lines","value":"40"},{"metric":"coverage","value":"20.0"},{"metric":"lines_to_cover","value":"50"}]},
			{"key":"proj:src/b.go","measures":[{"metric":"uncovered_lines","value":"7"},{"metric":"uncovered_conditions","value":"2"}]},
			{"key":"proj:src/c.go","path":"src/c.go","measures":[{"metric":"uncovered_lines","value":"0"},{"metric":"coverage","value":"100.0"}]}
		]}`),
	})

	rep, err := fetchCoverage(CoverageOptions{
		BaseURL:    srv.URL,
		ProjectKey: "proj",
		Token:      "tok",
		Branch:     "develop",
		FileLimit:  5,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if rep.Overall == nil || *rep.Overall.Coverage != 85.4 || *rep.Overall.BranchCoverage != 70.5 ||
		*rep.Overall.UncoveredLines != 96 || *rep.Overall.LinesToCover != 800 || *rep.Overall.UncoveredConditions != 59 {
		t.Errorf("unexpected overall metrics: %+v", rep.Overall)
	}
	if rep.NewCode == nil || *rep.NewCode.Coverage != 72.3 || *rep.NewCode.LinesToCover != 50 || *rep.NewCode.UncoveredLines != 14 {
		t.Errorf("expected new-code metrics read from period/periods, got %+v", rep.NewCode)
	}
	if rep.NewCode.BranchCoverage != nil {
		t.Errorf("expected missing new_branch_coverage to stay nil, got %v", *rep.NewCode.BranchCoverage)
	}

	if rep.QualityGate == nil || rep.QualityGate.Status != "ERROR" || len(rep.QualityGate.Conditions) != 1 ||
		rep.QualityGate.Conditions[0].Metric != "new_coverage" || rep.QualityGate.Conditions[0].Threshold != "80" {
		t.Errorf("expected only the new_coverage gate condition, got %+v", rep.QualityGate)
	}

	if rep.FilesRankedBy != "uncovered_lines" {
		t.Errorf("expected files ranked by uncovered_lines, got %q", rep.FilesRankedBy)
	}
	if len(rep.Files) != 2 {
		t.Fatalf("expected 2 files with uncovered lines (fully covered file dropped), got %+v", rep.Files)
	}
	if rep.Files[0].File != "src/a.go" || rep.Files[0].UncoveredLines != 40 || *rep.Files[0].Coverage != 20.0 {
		t.Errorf("unexpected first file: %+v", rep.Files[0])
	}
	if rep.Files[1].File != "src/b.go" || rep.Files[1].Coverage != nil || *rep.Files[1].UncoveredConditions != 2 {
		t.Errorf("expected path derived from key and nil coverage for second file, got %+v", rep.Files[1])
	}

	mq := fake.query("/api/measures/component")
	if mq.Get("component") != "proj" || mq.Get("branch") != "develop" || mq.Has("pullRequest") {
		t.Errorf("unexpected measures query: %v", mq)
	}
	for _, k := range append(append([]string{}, overallCoverageMetricKeys...), newCoverageMetricKeys...) {
		if !strings.Contains(","+mq.Get("metricKeys")+",", ","+k+",") {
			t.Errorf("expected metricKeys to contain %s, got %q", k, mq.Get("metricKeys"))
		}
	}
	gq := fake.query("/api/qualitygates/project_status")
	if gq.Get("projectKey") != "proj" || gq.Get("branch") != "develop" {
		t.Errorf("unexpected quality gate query: %v", gq)
	}
	tq := fake.query("/api/measures/component_tree")
	want := map[string]string{
		"component": "proj", "branch": "develop", "qualifiers": "FIL", "strategy": "leaves",
		"s": "metric", "metricSort": "uncovered_lines", "metricSortFilter": "withMeasuresOnly",
		"asc": "false", "ps": "5", "p": "1",
	}
	for k, v := range want {
		if tq.Get(k) != v {
			t.Errorf("component_tree param %s = %q, want %q", k, tq.Get(k), v)
		}
	}
	if tq.Has("metricPeriodSort") {
		t.Errorf("did not expect metricPeriodSort for overall ranking")
	}
	if !strings.Contains(tq.Get("metricKeys"), "uncovered_lines") {
		t.Errorf("metricSort metric must be part of metricKeys, got %q", tq.Get("metricKeys"))
	}
	if fake.auth["/api/measures/component"] != "tok" {
		t.Errorf("expected token sent as basic auth user")
	}
}

func TestFetchCoverage_PullRequestRanksByNewCode(t *testing.T) {
	srv, fake := newFakeCoverageServer(t, map[string]func(w http.ResponseWriter, r *http.Request){
		"/api/measures/component":          writeJSON(`{"component":{"measures":[{"metric":"new_coverage","period":{"value":"50.0"}}]}}`),
		"/api/qualitygates/project_status": writeJSON(`{"projectStatus":{"status":"OK","conditions":[]}}`),
		"/api/measures/component_tree": writeJSON(`{"components":[
			{"key":"proj:x.go","path":"x.go","measures":[{"metric":"new_uncovered_lines","period":{"value":"3"}},{"metric":"new_coverage","period":{"value":"40.0"}}]}
		]}`),
	})

	rep, err := fetchCoverage(CoverageOptions{BaseURL: srv.URL, ProjectKey: "proj", Token: "t", PullRequest: "42", FileLimit: 900})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if rep.Overall != nil {
		t.Errorf("expected nil overall metrics, got %+v", rep.Overall)
	}
	if rep.QualityGate != nil {
		t.Errorf("expected no gate when there are no coverage conditions, got %+v", rep.QualityGate)
	}
	if rep.FilesRankedBy != "new_uncovered_lines" || len(rep.Files) != 1 || rep.Files[0].UncoveredLines != 3 || *rep.Files[0].Coverage != 40.0 {
		t.Errorf("unexpected new-code files: by=%q files=%+v", rep.FilesRankedBy, rep.Files)
	}
	tq := fake.query("/api/measures/component_tree")
	if tq.Get("s") != "metricPeriod" || tq.Get("metricPeriodSort") != "1" || tq.Get("metricSort") != "new_uncovered_lines" ||
		tq.Get("pullRequest") != "42" || tq.Get("ps") != "500" {
		t.Errorf("unexpected new-code component_tree query: %v", tq)
	}
}

func TestFetchCoverage_NoCoverageDataAddsNoteAndSkipsFiles(t *testing.T) {
	srv, fake := newFakeCoverageServer(t, map[string]func(w http.ResponseWriter, r *http.Request){
		"/api/measures/component": writeJSON(`{"component":{"measures":[]}}`),
		// project_status deliberately missing (404): must not fail the report
	})

	rep, err := fetchCoverage(CoverageOptions{BaseURL: srv.URL, ProjectKey: "proj", Token: "t", FileLimit: 10})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if rep.Overall != nil || rep.NewCode != nil || rep.Note == "" {
		t.Errorf("expected nil metrics and a note, got %+v", rep)
	}
	if fake.query("/api/measures/component_tree") != nil {
		t.Errorf("did not expect a component_tree request without coverage data")
	}
	if !strings.Contains(formatCoverageText(rep), "no coverage data") {
		t.Errorf("expected text output to explain missing coverage, got:\n%s", formatCoverageText(rep))
	}
}

func TestFetchCoverage_ErrorsCarryStatusAndMessage(t *testing.T) {
	srv, _ := newFakeCoverageServer(t, map[string]func(w http.ResponseWriter, r *http.Request){
		"/api/measures/component": func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"errors":[{"msg":"Component key 'nope' not found"}]}`))
		},
	})
	_, err := fetchCoverage(CoverageOptions{BaseURL: srv.URL, ProjectKey: "nope", Token: "t"})
	if err == nil || !strings.Contains(err.Error(), "Status Code: 404") || !strings.Contains(err.Error(), "Component key 'nope' not found") {
		t.Fatalf("expected 404 error with SonarQube message, got %v", err)
	}

	unauth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer unauth.Close()
	_, err = fetchCoverage(CoverageOptions{BaseURL: unauth.URL, ProjectKey: "p", Token: "bad"})
	if err == nil || !strings.Contains(err.Error(), "Status Code: 401") || strings.Contains(err.Error(), "EOF") {
		t.Fatalf("expected 401 error without JSON EOF, got %v", err)
	}
}

const sourcesBody = `{"sources":[
	{"line":1,"code":"package x"},
	{"line":3,"lineHits":2,"isNew":false},
	{"line":4,"lineHits":0,"isNew":false},
	{"line":5,"lineHits":0,"isNew":true},
	{"line":6,"lineHits":0,"isNew":true},
	{"line":8,"lineHits":1,"conditions":4,"coveredConditions":2,"isNew":true},
	{"line":9,"lineHits":3,"conditions":2,"coveredConditions":2,"isNew":false},
	{"line":10,"lineHits":1,"conditions":2,"isNew":false},
	{"line":12,"lineHits":0,"conditions":2,"isNew":false}
]}`

func TestFetchUncoveredLines_ReportsRangesAndPartialConditions(t *testing.T) {
	srv, fake := newFakeCoverageServer(t, map[string]func(w http.ResponseWriter, r *http.Request){
		"/api/sources/lines": writeJSON(sourcesBody),
	})

	rep, err := fetchUncoveredLines(UncoveredLinesOptions{
		BaseURL:    srv.URL,
		ProjectKey: "proj",
		Token:      "t",
		File:       `.\src\x.go`,
		Branch:     "main",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	q := fake.query("/api/sources/lines")
	if q.Get("key") != "proj:src/x.go" || q.Get("branch") != "main" {
		t.Errorf("unexpected sources query: %v", q)
	}
	if rep.File != "src/x.go" || rep.LinesToCover != 8 || rep.CoveredLines != 4 {
		t.Errorf("unexpected counts: %+v", rep)
	}
	if !reflect.DeepEqual(rep.UncoveredLines, []int{4, 5, 6, 12}) {
		t.Errorf("unexpected uncovered lines: %v", rep.UncoveredLines)
	}
	if !reflect.DeepEqual(rep.UncoveredRanges, []string{"4-6", "12"}) {
		t.Errorf("unexpected uncovered ranges: %v", rep.UncoveredRanges)
	}
	wantPartial := []PartiallyCoveredLine{{Line: 8, Conditions: 4, CoveredConditions: 2}, {Line: 10, Conditions: 2, CoveredConditions: 0}}
	if !reflect.DeepEqual(rep.PartiallyCoveredLines, wantPartial) {
		t.Errorf("unexpected partially covered lines: %+v", rep.PartiallyCoveredLines)
	}
	if rep.Note != "" {
		t.Errorf("did not expect a note, got %q", rep.Note)
	}

	text := formatUncoveredLinesText(rep)
	if !strings.Contains(text, "Uncovered lines: 4-6, 12") || !strings.Contains(text, "line 8: 2 of 4 conditions covered") {
		t.Errorf("unexpected text output:\n%s", text)
	}
}

func TestFetchUncoveredLines_NewCodeOnlyAndNotes(t *testing.T) {
	srv, fake := newFakeCoverageServer(t, map[string]func(w http.ResponseWriter, r *http.Request){
		"/api/sources/lines": writeJSON(sourcesBody),
	})
	rep, err := fetchUncoveredLines(UncoveredLinesOptions{BaseURL: srv.URL, ProjectKey: "proj", Token: "t", File: "proj:src/x.go", PullRequest: "7", NewCodeOnly: true})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if q := fake.query("/api/sources/lines"); q.Get("key") != "proj:src/x.go" || q.Get("pullRequest") != "7" {
		t.Errorf("expected project prefix not doubled and pullRequest passed, got %v", q)
	}
	if !reflect.DeepEqual(rep.UncoveredLines, []int{5, 6}) || rep.LinesToCover != 3 || len(rep.PartiallyCoveredLines) != 1 {
		t.Errorf("unexpected new-code report: %+v", rep)
	}

	noIsNew, _ := newFakeCoverageServer(t, map[string]func(w http.ResponseWriter, r *http.Request){
		"/api/sources/lines": writeJSON(`{"sources":[{"line":1,"lineHits":0}]}`),
	})
	rep, err = fetchUncoveredLines(UncoveredLinesOptions{BaseURL: noIsNew.URL, ProjectKey: "proj", Token: "t", File: "a.go", NewCodeOnly: true})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(rep.Note, "does not mark new lines") {
		t.Errorf("expected note about missing isNew support, got %q", rep.Note)
	}

	noCoverage, _ := newFakeCoverageServer(t, map[string]func(w http.ResponseWriter, r *http.Request){
		"/api/sources/lines": writeJSON(`{"sources":[{"line":1},{"line":2}]}`),
	})
	rep, err = fetchUncoveredLines(UncoveredLinesOptions{BaseURL: noCoverage.URL, ProjectKey: "proj", Token: "t", File: "a.go"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if rep.LinesToCover != 0 || !strings.Contains(rep.Note, "no line coverage") || rep.UncoveredLines == nil {
		t.Errorf("expected empty (non-nil) report with note, got %+v", rep)
	}

	if _, err := fetchUncoveredLines(UncoveredLinesOptions{BaseURL: noCoverage.URL, ProjectKey: "proj", Token: "t", File: "  "}); err == nil {
		t.Errorf("expected error for empty file path")
	}
}

func TestLineRanges(t *testing.T) {
	cases := []struct {
		in   []int
		want []string
	}{
		{nil, []string{}},
		{[]int{7}, []string{"7"}},
		{[]int{1, 2, 3, 5, 7, 8}, []string{"1-3", "5", "7-8"}},
	}
	for _, c := range cases {
		if got := lineRanges(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("lineRanges(%v) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestFormatCoverageText_RendersSummaryGateAndFiles(t *testing.T) {
	cov, line, unc, total := 85.4, 88.0, 96, 800
	rep := CoverageReport{
		Project: "proj",
		Branch:  "main",
		Overall: &CoverageMetrics{Coverage: &cov, LineCoverage: &line, UncoveredLines: &unc, LinesToCover: &total},
		QualityGate: &CoverageGate{Status: "ERROR", Conditions: []CoverageGateCondition{
			{Metric: "new_coverage", Comparator: "LT", Threshold: "80", Actual: "72.3", Status: "ERROR"},
		}},
		FilesRankedBy: "uncovered_lines",
		Files:         []FileCoverage{{File: "src/a.go", Coverage: &cov, UncoveredLines: 40}},
	}
	out := formatCoverageText(rep)
	for _, want := range []string{
		"Coverage for project: proj (branch: main)",
		"85.4%", "96 / 800",
		"new_coverage: 72.3 (must be >= 80) ERROR",
		"Files with the most uncovered lines (overall code)",
		"src/a.go",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("expected output to contain %q, got:\n%s", want, out)
		}
	}
}
