# SonarSweep

![SonarSweep Logo](images/logo-tiny.png)

### Fetch SonarQube issues to clean, readable CSV files — beautifully

[![Go Version](https://img.shields.io/badge/Go-1.26+-00ADD8?style=flat-square&logo=go)](https://golang.org)
[![License](https://img.shields.io/badge/License-MIT-green?style=flat-square)](LICENSE)
[![Platform](https://img.shields.io/badge/Platform-macOS%20%7C%20Linux%20%7C%20Windows-blue?style=flat-square)](https://github.com/ariffrahimin/sonarsweep/releases)
[![Build](https://img.shields.io/github/actions/workflow/status/ariffrahimin/sonarsweep/release.yml?branch=main&style=flat-square&label=Build)](https://github.com/ariffrahimin/sonarsweep/actions/workflows/release.yml)

---

## Features

- **Beautiful TUI** — Interactive terminal interface with arrow-key navigation, from picking a project to the exported file
- **Smart Pagination** — Automatically handles large SonarQube projects with hundreds of issues (Note: SonarQube API has a strict 10,000 issue limit per search)
- **Flexible Filtering** — Filter by impact severities (BLOCKER, HIGH, MEDIUM, LOW) and software qualities (RELIABILITY, SECURITY, MAINTAINABILITY). Issues with INFO impact are not fetched
- **Clean CSV Export** — Outputs structured CSV files organized by project folder under `~/Downloads`
- **Test Coverage** — Shows overall and new-code coverage, the quality gate's coverage conditions, the least covered files, and the uncovered lines of any file (TUI results screen, `--coverage`, `--uncovered`)
- **Persistent Configuration** — JSON-based config saves your URL and projects between runs
- **CLI Flags** — Headless automation support for CI/CD pipelines with `--dry-run`, `--export`, `--quiet`, `--project`, `--branch`, `--pr`, `--overall`, `--coverage`, `--uncovered`, and `--json`
- **AI Agent & MCP Ready** — Built-in Model Context Protocol (`sonarsweep --mcp`) server, `--json` output, `--explain-rule`, `sonar-project.properties` auto-detection, and a portable Agent Skill (`SKILL.md`) for coding agents. Agents can fix issues and, on request, raise test coverage by writing tests for the lines SonarQube reports as uncovered
- **Secure Token Handling** — Token is securely stored in your operating system's native keychain (macOS Keychain, Windows Credential Manager, or Linux Secret Service) and never written to the config file. You can also supply it through the `USER_TOKEN` environment variable or a `.env` file

---

## Requirements

- **SonarQube 10.4 or newer** (Server or Community Build) to fetch issues. Older servers such as 9.9 LTA ignore the project and severity filters SonarSweep sends, so the results **can include issues from other projects**. `--coverage` and `--uncovered` do work on 9.9.
- `--branch` and `--pr` need a SonarQube edition with branch and pull request analysis (Developer Edition or higher). Community Build only has the main branch.

---

## Installation

### Option 1: Install Script (Fastest)

The install script automatically downloads the correct binary for your system (macOS, Linux, Windows) and adds it to your PATH. Restart your terminal afterwards. On Windows, run it from Git Bash (or MSYS2/Cygwin) with `unzip` installed, or download the `.zip` from the [releases page](https://github.com/ariffrahimin/sonarsweep/releases).

```bash
curl -sSL https://raw.githubusercontent.com/ariffrahimin/sonarsweep/main/install.sh | bash
```

### Option 2: Homebrew (Recommended for macOS/Linux)

```bash
brew tap ariffrahimin/sonarsweep
brew install sonarsweep
```

### Option 3: Build from Source

```bash
git clone https://github.com/ariffrahimin/sonarsweep.git
cd sonarsweep
go mod tidy
go build -o sonarsweep .
```

---

## Uninstall

The uninstall script removes the binary (including a Homebrew install) and the PATH entry. It keeps your saved settings and token, so to remove those too, run this **before** uninstalling:

```bash
sonarsweep --reset
rm -rf ~/.config/sonarsweep
```

### Quick (curl)
```bash
curl -sSL https://raw.githubusercontent.com/ariffrahimin/sonarsweep/main/uninstall.sh | bash
```

### Quick (local)
```bash
./uninstall.sh
```

### Homebrew
```bash
brew uninstall sonarsweep
```

### Manual
```bash
rm -rf ~/.sonarsweep
```
Then remove the PATH line from your shell config (`~/.zshrc`, `~/.bashrc`, etc.):
- `export PATH="$HOME/.sonarsweep/bin:$PATH"` + `# sonarsweep` comment
- Or `fish_add_path "$HOME/.sonarsweep/bin"` (fish)

---

## Quick Start

### Step 1: Set up your SonarQube Token

Create a User Token in SonarQube. SonarSweep will ask for this token on first run and store it securely in your operating system's native keychain.

> **Note:** Your token must have access to the SonarQube projects you want to fetch. Generate one from SonarQube → My Account → Security.

To skip the keychain, for example in CI, in a container, or on a Linux machine without a Secret Service (where saving the token fails), set `USER_TOKEN` instead. It can be an environment variable or a line in a `.env` file in the directory you run SonarSweep from, and it takes priority over the keychain:

```bash
USER_TOKEN=squ_12345 sonarsweep -p my-project --dry-run
```

### Step 2: Run SonarSweep

From curl or homebrew

```bash
sonarsweep
```
---
From the build

```bash
./sonarsweep
```

On the first run, SonarSweep will ask for your SonarQube URL, Project Key and Token, in that order. After that, it remembers your settings (with your token safely secured in the OS keychain).

### How to get project key

Find project keys in your SonarQube url after selecting project from project list.

Example url:

```
http://url-link:9000/dashboard?id=people-web-ppd
```

Project key is `people-web-ppd`. You can also paste the whole dashboard URL wherever SonarSweep asks for a project key, and it will pick out the key.

### Step 3: Navigate the TUI

```
↑/↓        Navigate the list
Space      Toggle selection (Software Qualities and Severities)
Enter      Confirm / Select
Esc        Go back / Quit
q          Quit (project list, results and error screens)
r          Return to the project list (error screen only)
```

The project list also has entries to add or remove a project, change the SonarQube URL, and update the token. After picking a project you choose software qualities, severities, and new or overall code. On the results screen, choose *Export another project* to go back to the list.

The TUI works with your saved URL and projects. It does not read `sonar-project.properties`; the CLI flags and the MCP server do.

Your CSV files will be saved in `~/Downloads`, in a folder named after each project (e.g. `~/Downloads/project-web-ppd/sonarqube_issues_20260425_143015.csv`). Use `--export <path>` to write somewhere else.

The results screen also shows the project's test coverage (overall and new code) and any coverage condition of its quality gate. If coverage cannot be read, the export still completes and the screen says why.

---

## CLI Flags

SonarSweep supports full command-line operation for automation and scripting. Any fetch flag (`-p`, `-s`, `--quality`, `-b`, `--pr`, `--overall`, `--export`, `--dry-run`, `--json`, `--explain-rule`, `--coverage`, `--uncovered`, `-q`) runs SonarSweep headless instead of opening the TUI. Headless runs fetch issues for the project given by `-p`, else `sonar.projectKey` from `sonar-project.properties` in the current directory, else the first saved project.

> **Got 0 issues?** By default only issues in the new code period are fetched, so try `--overall`. Also check the project key, branch and pull request ID: SonarQube answers with 0 issues, not an error, when one of them does not exist.

| Flag | Description | Example |
|------|-------------|---------|
| `-h`, `--help` | Show this help message | `sonarsweep --help` |
| `-v`, `--version` | Show version information | `sonarsweep --version` |
| `--reset` | Clear the saved URL, projects and filters, and delete the token from the OS keychain | `sonarsweep --reset` |
| `--config <path>` | Use a different config file | `sonarsweep --config /path/to/config.json` |
| `-c` | Shorthand for `--config` | `sonarsweep -c my-config.json` |
| `--view-config` | Print current configuration | `sonarsweep --view-config` |
| `--list-projects` | List all saved projects | `sonarsweep --list-projects` |
| `--add-project <key>` | Add a project to config (key or dashboard URL) | `sonarsweep --add-project my-project` |
| `--remove-project <key>` | Remove a project from config | `sonarsweep --remove-project my-project` |
| `--set-url <url>` | Set or update SonarQube URL | `sonarsweep --set-url http://localhost:9000` |
| `--set-token <token>` | Save or update token in OS keychain | `sonarsweep --set-token squ_12345` |
| `-p`, `--project <key>` | Select project key for headless run | `sonarsweep --project my-project --dry-run` |
| `--export <path>` | Override CSV export path (default: `~/Downloads/<project>/`) | `sonarsweep --export /tmp/output.csv` |
| `--dry-run` | Fetch issues without saving | `sonarsweep --dry-run` |
| `-q`, `--quiet` | Headless mode (no TUI) | `sonarsweep --quiet` |
| `-s`, `--severity <list>` | Filter by impact severities | `sonarsweep -s BLOCKER,HIGH --dry-run` |
| `--quality <list>` | Filter by software qualities | `sonarsweep --quality SECURITY,RELIABILITY --dry-run` |
| `-b`, `--branch <name>` | Read issues or coverage from a SonarQube branch | `sonarsweep -p my-project -b develop --dry-run` |
| `--pr <id>` | Read issues or coverage from a pull request | `sonarsweep -p my-project --pr 42 --dry-run` |
| `--overall` | Fetch overall code issues instead of new code only (default: new code period) | `sonarsweep --dry-run --overall` |
| `--json` | Output issues, rule details or coverage as JSON to stdout | `sonarsweep --json -s BLOCKER,HIGH` |
| `--explain-rule <key>` | Fetch rule description & remediation instructions | `sonarsweep --explain-rule go:S100` |
| `--coverage` | Show coverage (overall and new code), the quality gate's coverage conditions, and the files with the most uncovered lines | `sonarsweep --coverage -b main` |
| `--uncovered <file>` | Show the uncovered lines and partially covered conditions of a file, given relative to the repository root (cannot be combined with `--coverage`) | `sonarsweep --uncovered src/service/user.go` |
| `--limit <n>` | Number of files listed by `--coverage` (default 10, max 500) | `sonarsweep --coverage --limit 25` |
| `--new-code` | With `--coverage`, rank files by new-code uncovered lines; with `--uncovered`, only report new-code lines | `sonarsweep --coverage --new-code` |
| `--mcp` | Run as a Model Context Protocol (MCP) stdio server | `sonarsweep --mcp` |

---

## AI Agents, Skill & MCP Integration

SonarSweep lets AI coding agents (OpenCode, Claude Code, Cursor, Windsurf, GitHub Copilot) fetch and fix SonarQube issues **without needing `sonar-scanner` CLI** or exposing tokens in chat prompts.

### Option 1: Install the Agent Skill (`skills/sonarsweep/SKILL.md`)

```bash
npx skills add ariffrahimin/sonarsweep
```

This needs Node.js. Run it in your repository: it installs the skill to `.agents/skills/sonarsweep` and links it for agents with their own folder, such as `.claude/skills` for Claude Code.

Or copy `skills/sonarsweep/SKILL.md` into your agent's skills folder, e.g. `.claude/skills/sonarsweep/SKILL.md` for Claude Code or `.agents/skills/sonarsweep/SKILL.md` for agents that read the shared `.agents` folder.

The skill uses the MCP tools when they are connected, the `sonarsweep` CLI when it is installed, and plain `curl` against the SonarQube Web API otherwise.

### Option 2: Connect the Built-in MCP Server (`sonarsweep --mcp`)

Add `sonarsweep` to your MCP client configuration:

**Claude Code:**
```bash
claude mcp add sonarsweep -- sonarsweep --mcp
```

**Cursor / Windsurf / Claude Desktop (`mcpServers`):**
```json
{
  "mcpServers": {
    "sonarsweep": {
      "command": "sonarsweep",
      "args": ["--mcp"]
    }
  }
}
```

**OpenCode (`opencode.json`):**
```json
{
  "mcp": {
    "sonarsweep": {
      "type": "local",
      "command": ["sonarsweep", "--mcp"]
    }
  }
}
```

**VS Code / GitHub Copilot (`.vscode/mcp.json`):**
```json
{
  "servers": {
    "sonarsweep": {
      "type": "stdio",
      "command": "sonarsweep",
      "args": ["--mcp"]
    }
  }
}
```

> **Notes**
> - Desktop apps (e.g. Claude Desktop) may not see your shell's `PATH`. If the server fails to start, use the absolute path from `which sonarsweep` as `command` (the install script puts it at `~/.sonarsweep/bin/sonarsweep`).
> - `sonar-project.properties` is read from the server's working directory. Clients that do not start the server inside your repository can pass `repo_path` (the repository's absolute path) to each tool.
> - The server uses the same config file and keychain token as the CLI. Run `sonarsweep --set-url <url>` and `sonarsweep --set-token <token>` once (or set `USER_TOKEN`) before connecting.

**Exposed MCP Tools:**

| Tool | Arguments | Returns |
|------|-----------|---------|
| `sonarsweep_list_projects` | `repo_path` (optional) | Server URL, saved projects, and the `sonar.projectKey` detected from `sonar-project.properties` |
| `sonarsweep_fetch_issues` | `project`, `severity` (e.g. `"BLOCKER,HIGH"`), `quality` (e.g. `"SECURITY"`), `branch`, `pr`, `overall` (default `false`: new code period only), `repo_path` — all optional | JSON report with a severity summary and issues with repo-relative file paths, lines, rule keys, impact severities, and software qualities |
| `sonarsweep_explain_rule` | `rule` (required, e.g. `"go:S100"`), `repo_path` (optional) | SonarQube's rule description, root cause, and remediation guidance |
| `sonarsweep_get_coverage` | `project`, `branch`, `pr`, `new_code` (default `false`: rank files by overall uncovered lines; pull requests always use new code), `limit` (default 10, max 500), `repo_path` — all optional | Overall and new-code coverage, line/condition coverage, uncovered lines and conditions, the quality gate's coverage conditions, and the files with the most uncovered lines |
| `sonarsweep_get_uncovered_lines` | `file` (required, repo-relative), `project`, `branch`, `pr`, `new_code` (only new-code lines), `repo_path` | Uncovered line numbers and ranges, and lines whose conditions are only partially covered |

**Exposed MCP Prompt:**

| Prompt | Arguments | What it does |
|--------|-----------|--------------|
| `increase_coverage` | `target` (e.g. `80`), `file`, `project`, `branch`, `pr`, `repo_path` — all optional | Has the agent read coverage and the quality gate target, find uncovered lines, and write tests for them until the target is reached locally. In Claude Code it is available as `/mcp__sonarsweep__increase_coverage` |

You can also just ask the agent, e.g. *"show the SonarQube coverage"* or *"increase coverage of src/service/user.go"*. SonarQube's figures update after your CI pipeline runs the tests and the analysis again.

Line-level coverage comes from SonarQube's `api/sources/lines` endpoint, so the token needs the *See Source Code* permission on the project.

When `project` is omitted, the project key comes from `sonar-project.properties`, else the first saved project. A project key read from `sonar-project.properties` is sent to that file's `sonar.host.url` when it is set; otherwise the saved SonarQube URL is used.

---

## Configuration File

SonarSweep stores configuration in `~/.config/sonarsweep/config.json`:

```json
{
  "sonarqube_url": "http://12.345.678.199:9000",
  "projects": [
    "project-web-ppd",
    "project-web-stg",
    "project-api-ppd"
  ],
  "software_qualities": [
    "RELIABILITY",
    "SECURITY",
    "MAINTAINABILITY"
  ],
  "severities": [
    "BLOCKER",
    "HIGH",
    "MEDIUM",
    "LOW"
  ]
}
```

### Managing Projects via CLI

```bash
# Add a new project
sonarsweep --add-project new-project-key

# List all saved projects
sonarsweep --list-projects

# Remove a project
sonarsweep --remove-project new-project-key

# Reset (clear URL, projects and filters, and delete the saved token)
sonarsweep --reset

# View current configuration
sonarsweep --view-config
```

---

## Development

### Build

```bash
go build -o sonarsweep .
```

### Test

```bash
go test ./...
```

### Run

```bash
go run .
```

---

## Contributing

Contributions are welcome! Please feel free to submit a Pull Request. For major changes, please open an issue first to discuss what you would like to change.

1. Fork the repository
2. Create your feature branch (`git checkout -b feature/amazing-feature`)
3. Commit your changes (`git commit -m 'Add some amazing feature'`)
4. Push to the branch (`git push origin feature/amazing-feature`)
5. Open a Pull Request

---

## License

This project is licensed under the MIT License — see the [LICENSE](LICENSE) file for details.

---

**Made with ❤️ for the SonarQube community**
