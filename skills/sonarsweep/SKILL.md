---
name: sonarsweep
description: Fetch, triage, and remediate SonarQube issues, code smells, bugs, and security vulnerabilities, and show or increase SonarQube test coverage, without needing sonar-scanner CLI. Use when the user mentions SonarQube, sonarsweep, quality gate failures, sonar issues, fixing static analysis findings, sonar coverage, uncovered lines, or raising test coverage.
---

# SonarSweep — AI SonarQube Issue Triage, Remediation & Coverage

Extract open SonarQube issues, rule guidance, and test coverage directly from the SonarQube server API (via the `sonarsweep` MCP server, the `sonarsweep` CLI, or `curl`) without running `sonar-scanner`, then remediate findings or write tests in the local repository.

For coverage requests ("show coverage", "increase coverage to 80%", "cover this file"), skip to **Coverage: Show & Increase** below.

All three paths default to the **new code period** only. Ask for overall code (`overall: true`, `--overall`, or dropping `inNewCodePeriod`) when the user wants every open issue, or when the new-code query returns nothing.

## Step 1: Discover Project & Fetch Issues

Resolve the target project and retrieve open issues as structured JSON. Choose the first path that is available:

1. **MCP path (`sonarsweep_*` tools are available)**:
   - Call `sonarsweep_list_projects` to see the server URL, saved projects, and the project key detected from `sonar-project.properties`.
   - Call `sonarsweep_fetch_issues` with `severity` (e.g. `"BLOCKER,HIGH"`), and optionally `project`, `quality`, `branch`, `pr`, and `overall`.
   - Pass `repo_path` (the absolute path of the repository root) to every tool when the MCP client may not start the server inside the repository, so `sonar-project.properties` is found.
   - Call `sonarsweep_explain_rule` with `rule` for rule guidance (Step 2).

2. **CLI path (`sonarsweep` installed)**:
   - Run `sonarsweep --json -s BLOCKER,HIGH` from the repository root. The project key comes from `-p`, else `sonar.projectKey` in `sonar-project.properties`, else the first saved project. When the key comes from `sonar-project.properties` and that file sets `sonar.host.url`, that host is used; otherwise the URL saved in `~/.config/sonarsweep/config.json` is used. The token comes from `USER_TOKEN` (environment or `.env`) or the OS keychain.
   - Pass `-p <project_key>` to target a specific project, `-b <branch>` for a branch, `--pr <id>` for a pull request, `--quality SECURITY,RELIABILITY,MAINTAINABILITY` to narrow qualities, or `--overall` to include issues outside the new code period.
   - If the user asked for all severities, use `-s BLOCKER,HIGH,MEDIUM,LOW` from the start.

3. **Fallback path (`sonarsweep` not installed)**:
   - Resolve `SONAR_URL` and `PROJECT_KEY` from `sonar-project.properties` (`sonar.host.url`, `sonar.projectKey`) or `~/.config/sonarsweep/config.json` (`sonarqube_url`, `projects`).
   - Resolve `USER_TOKEN` from the environment, or from the OS keychain where SonarSweep stored it:
     - macOS (SonarSweep stores the token base64-encoded with a `go-keyring-base64:` prefix):
       ```bash
       USER_TOKEN=$(security find-generic-password -s sonarsweep -a user_token -w 2>/dev/null | sed 's/^go-keyring-base64://' | base64 -d)
       ```
     - Linux: `USER_TOKEN=$(secret-tool lookup service sonarsweep username user_token 2>/dev/null)`
     - Windows: the token is in Credential Manager under the target `sonarsweep:user_token`, which stock shells cannot read. Ask the user to set `USER_TOKEN` in the environment (never paste it into chat), or to install `sonarsweep`.
   - Query the SonarQube Web API directly (mirrors the CLI defaults; drop `&inNewCodePeriod=true` for overall code, and add `&branch=<name>` or `&pullRequest=<id>` when needed):
     ```bash
     curl -s -u "${USER_TOKEN}:" \
       "${SONAR_URL}/api/issues/search?componentKeys=${PROJECT_KEY}&statuses=OPEN,CONFIRMED&impactSeverities=BLOCKER,HIGH&inNewCodePeriod=true&ps=500"
     ```
   - The raw API returns `component` as `<project_key>:<path>` and an `impacts` array; strip the `<project_key>:` prefix to get the repo-relative file path.

**Completion criterion**: You have the list of open issues with repo-relative `file` paths, `line` numbers, `rule` keys, `impact_severity`, `software_quality`, and `message`.

## Step 2: Triage by Severity, Quality & File Locality

1. Order issues by impact severity (`BLOCKER` → `HIGH` → `MEDIUM` → `LOW`) and software quality (`SECURITY` → `RELIABILITY` → `MAINTAINABILITY`).
2. Group issues by `file` so all findings in a single file are fixed together in one pass.
3. For any unfamiliar `rule` key where the required fix is non-obvious from `message`, fetch the rule remediation spec before editing:
   - With MCP: `sonarsweep_explain_rule` with `{"rule": "<rule_key>"}`
   - With the CLI: `sonarsweep --explain-rule <rule_key>` (add `--json` for structured output)
   - Fallback with `curl`: `curl -s -u "${USER_TOKEN}:" "${SONAR_URL}/api/rules/show?key=<rule_key>"`

**Completion criterion**: Every targeted issue is grouped by file and its rule requirement is understood.

## Step 3: Remediate & Verify

For each grouped file:

1. Read the target `file` around the reported `line`.
2. Apply the minimal code change that satisfies the SonarQube rule without altering external behavior.
3. Run the repository's test suite and linter/typechecker after each logical batch.

**Completion criterion**: Every targeted SonarQube issue is fixed in code with all local tests and build checks passing, or explicitly documented as an intentional exception with rationale.

## Coverage: Show & Increase

Use this workflow when the user asks to show SonarQube coverage, or to increase it. Resolve `project`, `branch`/`pr`, and `repo_path` the same way as in Step 1.

### Step C1: Read Coverage

1. **MCP path**: call `sonarsweep_get_coverage` (optionally with `project`, `branch`, `pr`, `new_code`, `limit`, `repo_path`). It returns:
   - `overall` and `new_code`: `coverage`, `line_coverage`, `branch_coverage` (condition coverage), `lines_to_cover`, `uncovered_lines`, `conditions_to_cover`, `uncovered_conditions`. A missing field or `null` means SonarQube has no value, not 0%.
   - `quality_gate`: only the coverage conditions of the quality gate, with `threshold` and `actual` (e.g. `new_coverage` must be >= 80).
   - `files`: the files with the most uncovered lines (`files_ranked_by` says whether overall or new code), each with a repo-relative `file`.
   - `note`: set when the project has no coverage data at all.
2. **CLI path**: `sonarsweep --coverage` (add `--json` for structured output, `-p`, `-b`, `--pr`, `--limit <n>`, `--new-code` to rank files by new-code uncovered lines).
3. **Fallback path** (`curl`, using `SONAR_URL`, `PROJECT_KEY`, `USER_TOKEN` from Step 1; add `&branch=<name>` or `&pullRequest=<id>` when needed):
   ```bash
   curl -s -u "${USER_TOKEN}:" "${SONAR_URL}/api/measures/component?component=${PROJECT_KEY}&metricKeys=coverage,line_coverage,branch_coverage,lines_to_cover,uncovered_lines,uncovered_conditions,new_coverage,new_lines_to_cover,new_uncovered_lines"
   curl -s -u "${USER_TOKEN}:" "${SONAR_URL}/api/qualitygates/project_status?projectKey=${PROJECT_KEY}"
   curl -s -u "${USER_TOKEN}:" "${SONAR_URL}/api/measures/component_tree?component=${PROJECT_KEY}&qualifiers=FIL&strategy=leaves&metricKeys=coverage,uncovered_lines&s=metric&metricSort=uncovered_lines&metricSortFilter=withMeasuresOnly&asc=false&ps=10"
   ```
   New-code metrics (`new_*`) carry their value in `period.value` instead of `value`.

When the user only asked to see coverage, present the summary, the quality gate's coverage conditions, and the least covered files, and stop here.

If there is no coverage data, tell the user the CI analysis must import a coverage report (e.g. `sonar.go.coverage.reportPaths`, `sonar.javascript.lcov.reportPaths`, `sonar.python.coverage.reportPaths`, `sonar.coverage.jacoco.xmlReportPaths`) and stop.

### Step C2: Find Uncovered Lines

Pick the target: the percentage the user asked for, else the threshold of the quality gate's coverage condition (`new_coverage` is about new code, `coverage` about overall code), else ask the user. Work through the files most uncovered lines first, or only the file the user named.

For each file:

1. **MCP path**: `sonarsweep_get_uncovered_lines` with `file` (the `file` value from Step C1; add `new_code: true` to see only new-code lines). It returns `uncovered_lines`, `uncovered_ranges` (e.g. `"12-18"`), and `partially_covered_lines` (lines where only some conditions/branches ran).
2. **CLI path**: `sonarsweep --uncovered <file>` (add `--json`, `--new-code`, `-b`, `--pr`).
3. **Fallback path**: `curl -s -u "${USER_TOKEN}:" "${SONAR_URL}/api/sources/lines?key=${PROJECT_KEY}:<file>"`. A line with `"lineHits": 0` is uncovered; a line with `coveredConditions` < `conditions` is partially covered; lines without `lineHits` are not executable.

### Step C3: Write Tests & Verify

1. Read the source around the uncovered ranges and partially covered conditions, and the existing tests for that code.
2. Write or extend unit tests that execute those lines and both outcomes of each partially covered condition, following the repository's test framework, file locations, and naming. Every test must assert on real behaviour; never add assertion-free tests just to raise the number.
3. Do not change production code to make it easier to cover unless the user agrees. Skip generated code and trivial code that is not worth testing, and say so.
4. Run the test suite with coverage locally after each file; fix or remove any added test that fails. Never leave the suite failing.

**Completion criterion**: Local coverage reaches the target (or the remaining lines are explained as not reasonably testable), all tests pass, and you report the files covered, tests added, and local coverage before and after. SonarQube's figures only change after CI runs the tests and the analysis again; say so.
