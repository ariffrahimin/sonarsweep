---
name: sonarsweep
description: Fetch, triage, and remediate SonarQube issues, code smells, bugs, and security vulnerabilities without needing sonar-scanner CLI. Use when the user mentions SonarQube, sonarsweep, quality gate failures, sonar issues, or fixing static analysis findings.
---

# SonarSweep — AI SonarQube Issue Triage & Remediation

Extract open SonarQube issues and rule guidance directly from the SonarQube server API (via the `sonarsweep` MCP server, the `sonarsweep` CLI, or `curl`) without running `sonar-scanner`, then remediate findings in the local repository.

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
