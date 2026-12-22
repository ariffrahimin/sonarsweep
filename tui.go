package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/list"
	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/table"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/joho/godotenv"
)

var (
	availableProjects          []list.Item
	availableSoftwareQualities []string
	availableSeverities        []string
)

type item string

func (i item) FilterValue() string { return string(i) }
func (i item) Title() string       { return string(i) }
func (i item) Description() string {
	switch i {
	case "+ Add New Project":
		return "Add a new project key"
	case "- Remove Project":
		return "Remove an existing project"
	case "* Change SonarQube URL":
		return "Update the SonarQube server URL"
	case "* Update Token":
		return "Update the authentication token in OS keychain"
	}
	return "Fetch issues for this project"
}

type sessionState int

const (
	stateURL sessionState = iota
	stateNewProject
	stateToken
	stateProject
	stateQualities
	stateSeverities
	stateCodePeriod
	stateFetching
	statePrompt
	stateRemoveProject
	stateError
)

type issuesFetchedMsg struct {
	issues      []Issue
	total       int
	truncated   bool
	err         error
	coverage    *CoverageReport
	coverageErr error
}

func fetchIssuesCmd(baseURL, projectKey, token string, softwareQualities, severities []string, isNewCodePeriod bool) tea.Cmd {
	return func() tea.Msg {
		res, err := fetchIssuesWithOptions(FetchOptions{
			BaseURL:           baseURL,
			ProjectKey:        projectKey,
			Token:             token,
			SoftwareQualities: softwareQualities,
			Severities:        severities,
			IsNewCodePeriod:   isNewCodePeriod,
		})
		if err != nil {
			return issuesFetchedMsg{err: err}
		}
		msg := issuesFetchedMsg{
			issues:    res.Issues,
			total:     res.Total,
			truncated: res.Truncated,
			err:       nil,
		}
		// Coverage is extra information: a failure here must not block the export.
		cov, covErr := fetchCoverage(CoverageOptions{
			BaseURL:    baseURL,
			ProjectKey: projectKey,
			Token:      token,
		})
		if covErr != nil {
			msg.coverageErr = covErr
		} else {
			msg.coverage = &cov
		}
		return msg
	}
}

type model struct {
	state sessionState

	// Config
	config Config

	// UI
	width  int
	height int

	// URL
	urlInput textinput.Model
	urlError string

	// New Project
	newProjectInput textinput.Model
	newProjectError string

	// Token
	tokenInput textinput.Model
	token      string

	// Project
	projectList list.Model
	projectKey  string

	// Remove Project
	removeProjectCursor int

	// Qualities
	qualitiesCursor   int
	selectedQualities map[int]struct{}
	softwareQualities []string

	// Severities
	severitiesCursor   int
	selectedSeverities map[int]struct{}
	severities         []string

	// Code Period
	codePeriodCursor int
	isNewCodePeriod  bool

	// Prompt
	promptCursor int

	// Fetching
	spinner   spinner.Model
	fetchErr  error
	issues    []Issue
	total     int
	truncated bool

	// Coverage
	coverage    *CoverageReport
	coverageErr error

	// Done
	summaryTable table.Model
	savedFile    string
}

func buildProjectListItems(projects []string) []list.Item {
	items := make([]list.Item, 0, len(projects)+4)
	for _, p := range projects {
		items = append(items, item(p))
	}
	if len(projects) > 0 {
		items = append(items, item("- Remove Project"), item("+ Add New Project"))
	} else {
		items = append(items, item("+ Add New Project"))
	}
	items = append(items, item("* Change SonarQube URL"), item("* Update Token"))
	return items
}

func initialModel() model {
	godotenv.Load()
	token := os.Getenv("USER_TOKEN")

	config := loadConfig()
	SONAR_URL = config.SonarURL
	availableSoftwareQualities = defaultConfig.SoftwareQualities
	availableSeverities = defaultConfig.Severities

	if token == "" {
		token, _ = GetToken()
	}

	availableProjects = buildProjectListItems(config.Projects)

	state := stateProject
	if config.SonarURL == "" {
		state = stateURL
	} else if len(config.Projects) == 0 {
		state = stateNewProject
	} else if token == "" {
		state = stateToken
	}

	uiURL := textinput.New()
	uiURL.Placeholder = "http://localhost:9000"
	uiURL.Focus()
	uiURL.CharLimit = 256
	uiURL.Width = 50
	uiURL.PromptStyle = highlightStyle
	uiURL.TextStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("205"))

	uiProj := textinput.New()
	uiProj.Placeholder = "people-web-ppd"
	uiProj.Focus()
	uiProj.CharLimit = 256
	uiProj.Width = 50
	uiProj.PromptStyle = highlightStyle
	uiProj.TextStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("205"))

	ti := textinput.New()
	ti.Placeholder = "Enter SonarQube Token"
	ti.Focus()
	ti.CharLimit = 156
	ti.Width = 40
	ti.EchoMode = textinput.EchoPassword
	ti.EchoCharacter = '•'
	ti.PromptStyle = highlightStyle
	ti.TextStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("205"))

	delegate := list.NewDefaultDelegate()
	delegate.Styles.SelectedTitle = delegate.Styles.SelectedTitle.Foreground(lipgloss.Color("212")).BorderLeftForeground(lipgloss.Color("212"))
	delegate.Styles.SelectedDesc = delegate.Styles.SelectedDesc.Foreground(lipgloss.Color("212")).BorderLeftForeground(lipgloss.Color("212"))

	pl := list.New(availableProjects, delegate, 0, 0)
	pl.Title = "Select a project"
	pl.SetShowTitle(false)
	pl.SetShowStatusBar(false)
	pl.SetFilteringEnabled(false)

	s := spinner.New()
	s.Spinner = spinner.Dot
	s.Style = lipgloss.NewStyle().Foreground(lipgloss.Color("205"))

	return model{
		state:              state,
		config:             config,
		token:              token,
		tokenInput:         ti,
		urlInput:           uiURL,
		newProjectInput:    uiProj,
		projectList:        pl,
		selectedQualities:  make(map[int]struct{}),
		selectedSeverities: make(map[int]struct{}),
		severities:         config.Severities,
		isNewCodePeriod:    true,
		spinner:            s,
	}
}

func (m model) Init() tea.Cmd {
	if m.state == stateToken || m.state == stateURL || m.state == stateNewProject {
		return textinput.Blink
	}
	return nil
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	var cmds []tea.Cmd

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height

		// Update list dimensions accounting for margins and titles
		h, v := appStyle.GetFrameSize()
		m.projectList.SetSize(msg.Width-h, msg.Height-v-12) // -12 to account for the larger ASCII art header

	case tea.KeyMsg:
		if msg.Type == tea.KeyCtrlC {
			return m, tea.Quit
		}
		if msg.Type == tea.KeyEsc {
			switch m.state {
			case stateQualities:
				m.state = stateProject
				return m, nil
			case stateSeverities:
				m.state = stateQualities
				return m, nil
			case stateCodePeriod:
				m.state = stateSeverities
				return m, nil
			case stateNewProject:
				if len(m.config.Projects) > 0 {
					m.newProjectError = ""
					m.newProjectInput.SetValue("")
					m.state = stateProject
					return m, nil
				}
				return m, tea.Quit
			case stateURL:
				if m.config.SonarURL != "" {
					m.urlError = ""
					m.state = stateProject
					return m, nil
				}
				return m, tea.Quit
			case stateToken:
				if m.token != "" {
					m.state = stateProject
					return m, nil
				}
				return m, tea.Quit
			case stateRemoveProject:
				m.removeProjectCursor = 0
				m.state = stateProject
				return m, nil
			case stateError:
				// Handled below
			default:
				return m, tea.Quit
			}
		}

		switch m.state {
		case stateURL:
			if msg.Type == tea.KeyEnter {
				url := strings.TrimSpace(m.urlInput.Value())
				url = strings.TrimRight(url, "/")
				if !isValidURL(url) {
					m.urlError = "Invalid URL. Must start with http:// or https:// and have a valid host"
					return m, nil
				}
				m.urlError = ""
				SONAR_URL = url
				m.config.SonarURL = url
				if err := saveConfig(m.config); err != nil {
					m.fetchErr = fmt.Errorf("failed to save config: %w", err)
					m.state = stateError
					return m, nil
				}

				if len(m.config.Projects) == 0 {
					m.state = stateNewProject
				} else if m.token == "" {
					m.state = stateToken
				} else {
					m.state = stateProject
				}

				return m, nil
			}

		case stateNewProject:
			if msg.Type == tea.KeyEnter {
				proj := normalizeProjectKey(m.newProjectInput.Value())
				if proj != "" {
					for _, existingProject := range m.config.Projects {
						if existingProject == proj {
							m.newProjectError = "Project already exists!"
							return m, nil
						}
					}
					m.newProjectError = ""
					m.newProjectInput.SetValue("")
					m.config.Projects = append(m.config.Projects, proj)
					if err := saveConfig(m.config); err != nil {
						m.fetchErr = fmt.Errorf("failed to save config: %w", err)
						m.state = stateError
						return m, nil
					}

					availableProjects = buildProjectListItems(m.config.Projects)
					m.projectList.SetItems(availableProjects)

					if m.token == "" {
						m.state = stateToken
					} else {
						m.state = stateProject
					}
				}
				return m, nil
			}

		case stateToken:
			if msg.Type == tea.KeyEnter {
				tokenVal := strings.TrimSpace(m.tokenInput.Value())
				if tokenVal != "" {
					m.token = tokenVal
					m.tokenInput.SetValue("")
					if err := StoreToken(m.token); err != nil {
						m.fetchErr = fmt.Errorf("failed to store token: %w", err)
						m.state = stateError
						return m, nil
					}
					m.state = stateProject
				}
				return m, nil
			}

		case stateProject:
			if msg.Type == tea.KeyEnter {
				if i, ok := m.projectList.SelectedItem().(item); ok {
					switch i {
					case "+ Add New Project":
						m.newProjectError = ""
						m.newProjectInput.Focus()
						m.state = stateNewProject
						return m, textinput.Blink
					case "- Remove Project":
						m.removeProjectCursor = 0
						m.state = stateRemoveProject
						return m, nil
					case "* Change SonarQube URL":
						m.urlError = ""
						m.urlInput.SetValue(m.config.SonarURL)
						m.urlInput.Focus()
						m.state = stateURL
						return m, textinput.Blink
					case "* Update Token":
						m.tokenInput.SetValue("")
						m.tokenInput.Focus()
						m.state = stateToken
						return m, textinput.Blink
					}
					m.projectKey = string(i)

					m.selectedQualities = make(map[int]struct{})
					for idx, sq := range availableSoftwareQualities {
						for _, configSQ := range m.config.SoftwareQualities {
							if sq == configSQ {
								m.selectedQualities[idx] = struct{}{}
								break
							}
						}
					}
					m.state = stateQualities
				}
				return m, nil
			}

		case stateQualities:
			switch msg.String() {
			case "up", "k":
				if m.qualitiesCursor > 0 {
					m.qualitiesCursor--
				}
			case "down", "j":
				if m.qualitiesCursor < len(availableSoftwareQualities)-1 {
					m.qualitiesCursor++
				}
			case " ":
				_, ok := m.selectedQualities[m.qualitiesCursor]
				if ok {
					delete(m.selectedQualities, m.qualitiesCursor)
				} else {
					m.selectedQualities[m.qualitiesCursor] = struct{}{}
				}
			case "enter":
				if len(m.selectedQualities) > 0 {
					m.softwareQualities = nil
					for i, sq := range availableSoftwareQualities {
						if _, ok := m.selectedQualities[i]; ok {
							m.softwareQualities = append(m.softwareQualities, sq)
						}
					}
					m.config.SoftwareQualities = m.softwareQualities
					if err := saveConfig(m.config); err != nil {
						m.fetchErr = fmt.Errorf("failed to save config: %w", err)
						m.state = stateError
						return m, nil
					}

					m.selectedSeverities = make(map[int]struct{})
					for i, sq := range availableSeverities {
						for _, configSQ := range m.config.Severities {
							if sq == configSQ {
								m.selectedSeverities[i] = struct{}{}
								break
							}
						}
					}

					m.state = stateSeverities

					return m, nil
				}
			}

		case stateSeverities:
			switch msg.String() {
			case "up", "k":
				if m.severitiesCursor > 0 {
					m.severitiesCursor--
				}
			case "down", "j":
				if m.severitiesCursor < len(availableSeverities)-1 {
					m.severitiesCursor++
				}
			case " ":
				_, ok := m.selectedSeverities[m.severitiesCursor]
				if ok {
					delete(m.selectedSeverities, m.severitiesCursor)
				} else {
					m.selectedSeverities[m.severitiesCursor] = struct{}{}
				}
			case "enter":
				if len(m.selectedSeverities) > 0 {
					m.severities = nil
					for i, sev := range availableSeverities {
						if _, ok := m.selectedSeverities[i]; ok {
							m.severities = append(m.severities, sev)
						}
					}
					m.config.Severities = m.severities
					if err := saveConfig(m.config); err != nil {
						m.fetchErr = fmt.Errorf("failed to save config: %w", err)
						m.state = stateError
						return m, nil
					}
					m.state = stateCodePeriod
					return m, nil
				}
			}

		case stateCodePeriod:
			switch msg.String() {
			case "up", "k":
				if m.codePeriodCursor > 0 {
					m.codePeriodCursor--
				}
			case "down", "j":
				if m.codePeriodCursor < 1 {
					m.codePeriodCursor++
				}
			case "enter":
				m.isNewCodePeriod = m.codePeriodCursor == 0
				m.state = stateFetching
				return m, tea.Batch(m.spinner.Tick, fetchIssuesCmd(m.config.SonarURL, m.projectKey, m.token, m.softwareQualities, m.severities, m.isNewCodePeriod))
			}

		case stateRemoveProject:
			switch msg.String() {
			case "up", "k":
				if m.removeProjectCursor > 0 {
					m.removeProjectCursor--
				}
			case "down", "j":
				if m.removeProjectCursor < len(m.config.Projects)-1 {
					m.removeProjectCursor++
				}
			case "enter":
				if len(m.config.Projects) > 0 {
					m.config.Projects = append(m.config.Projects[:m.removeProjectCursor], m.config.Projects[m.removeProjectCursor+1:]...)
					if err := saveConfig(m.config); err != nil {
						m.fetchErr = fmt.Errorf("failed to save config: %w", err)
						m.state = stateError
						return m, nil
					}

					availableProjects = buildProjectListItems(m.config.Projects)
					m.projectList.SetItems(availableProjects)

					m.removeProjectCursor = 0
					m.state = stateProject
				}
				return m, nil
			case "esc":
				m.removeProjectCursor = 0
				m.state = stateProject
				return m, nil
			}

		case stateError:
			if msg.String() == "r" {
				m.fetchErr = nil
				m.state = stateProject
				return m, nil
			}
			if msg.String() == "q" || msg.Type == tea.KeyCtrlC || msg.Type == tea.KeyEsc || msg.Type == tea.KeyEnter {
				return m, tea.Quit
			}
		}
	}

	switch m.state {
	case stateURL:
		m.urlInput, cmd = m.urlInput.Update(msg)
		cmds = append(cmds, cmd)

	case stateNewProject:
		m.newProjectInput, cmd = m.newProjectInput.Update(msg)
		cmds = append(cmds, cmd)

	case stateToken:
		m.tokenInput, cmd = m.tokenInput.Update(msg)
		cmds = append(cmds, cmd)

	case stateProject:
		m.projectList, cmd = m.projectList.Update(msg)
		cmds = append(cmds, cmd)

	case stateFetching:
		switch msg := msg.(type) {
		case issuesFetchedMsg:
			if msg.err != nil {
				m.fetchErr = msg.err
				m.state = stateError
				return m, nil
			}
			m.issues = msg.issues
			m.total = msg.total
			m.truncated = msg.truncated
			m.coverage = msg.coverage
			m.coverageErr = msg.coverageErr
			m.buildSummaryTable()
			var err error
			m.savedFile, err = exportToCSV(m.issues, m.projectKey)
			if err != nil {
				m.fetchErr = fmt.Errorf("failed to save CSV: %w", err)
				m.state = stateError
				return m, nil
			}
			m.state = statePrompt
			return m, nil
		case spinner.TickMsg:
			m.spinner, cmd = m.spinner.Update(msg)
			cmds = append(cmds, cmd)
		}

	case statePrompt:
		switch msg := msg.(type) {
		case tea.KeyMsg:
			switch msg.String() {
			case "up", "k":
				if m.promptCursor > 0 {
					m.promptCursor--
				}
			case "down", "j":
				if m.promptCursor < 1 {
					m.promptCursor++
				}
			case "enter":
				if m.promptCursor == 0 {
					m.projectKey = ""
					m.softwareQualities = nil
					m.selectedQualities = make(map[int]struct{})
					m.severities = m.config.Severities
					m.selectedSeverities = make(map[int]struct{})
					m.issues = nil
					m.total = 0
					m.truncated = false
					m.coverage = nil
					m.coverageErr = nil
					m.qualitiesCursor = 0
					m.severitiesCursor = 0
					m.codePeriodCursor = 0
					m.isNewCodePeriod = true
					m.savedFile = ""
					m.promptCursor = 0
					m.state = stateProject
					return m, nil
				}
				if m.promptCursor == 1 {
					return m, tea.Quit
				}
			case "q":
				return m, tea.Quit
			}
		}
	}

	return m, tea.Batch(cmds...)
}

func (m *model) buildSummaryTable() {
	severityCounts := map[string]int{
		"BLOCKER": 0,
		"HIGH":    0,
		"MEDIUM":  0,
		"LOW":     0,
	}

	for _, issue := range m.issues {
		severityCounts[issue.Severity]++
	}

	columns := []table.Column{
		{Title: "Impact Severity", Width: 20},
		{Title: "Count", Width: 10},
	}

	rows := []table.Row{
		{"BLOCKER", strconv.Itoa(severityCounts["BLOCKER"])},
		{"HIGH", strconv.Itoa(severityCounts["HIGH"])},
		{"MEDIUM", strconv.Itoa(severityCounts["MEDIUM"])},
		{"LOW", strconv.Itoa(severityCounts["LOW"])},
		{"Total", strconv.Itoa(len(m.issues))},
	}

	t := table.New(
		table.WithColumns(columns),
		table.WithRows(rows),
		table.WithFocused(false),
		table.WithHeight(6),
	)

	s := table.DefaultStyles()
	s.Header = s.Header.
		BorderStyle(lipgloss.NormalBorder()).
		BorderForeground(lipgloss.Color("240")).
		BorderBottom(true).
		Bold(true)
	s.Selected = s.Selected.
		Foreground(lipgloss.Color("229")).
		Background(lipgloss.Color("63")).
		Bold(false)

	t.SetStyles(s)
	m.summaryTable = t
}

func (m model) View() string {
	var b strings.Builder

	// Global Header
	b.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color("205")).Bold(true).Render(asciiArt))
	b.WriteString("\n\n")

	switch m.state {
	case stateURL:
		b.WriteString(subtitleStyle.Render("SonarQube Configuration"))
		b.WriteString("\n")
		b.WriteString(subtextStyle.Render("Enter your SonarQube URL (e.g., http://localhost:9000):"))
		b.WriteString("\n\n")
		b.WriteString(m.urlInput.View())
		if m.urlError != "" {
			b.WriteString("\n")
			b.WriteString(errorStyle.Render(m.urlError))
		}
		b.WriteString("\n\n")
		b.WriteString(helpStyle.Render("(Press Enter to continue, Esc to quit)"))

	case stateNewProject:
		b.WriteString(subtitleStyle.Render("SonarQube Configuration"))
		b.WriteString("\n")
		b.WriteString(subtextStyle.Render("Enter the SonarQube Project Key:"))
		b.WriteString("\n\n")
		b.WriteString(m.newProjectInput.View())
		if m.newProjectError != "" {
			b.WriteString("\n")
			b.WriteString(errorStyle.Render(m.newProjectError))
		}
		b.WriteString("\n\n")
		b.WriteString(helpStyle.Render("(Press Enter to continue, Esc to quit)"))

	case stateToken:
		b.WriteString(subtitleStyle.Render("Authentication Required"))
		b.WriteString("\n")
		b.WriteString(subtextStyle.Render("Token not found in OS keychain or USER_TOKEN environment variable."))
		b.WriteString("\n\n")
		b.WriteString(m.tokenInput.View())
		b.WriteString("\n")
		b.WriteString(helpStyle.Render("(Press Enter to continue, Esc to quit)"))

	case stateProject:
		b.WriteString(subtitleStyle.Render("Select a Project"))
		b.WriteString("\n")
		b.WriteString(m.projectList.View())

	case stateQualities:
		b.WriteString(subtitleStyle.Render("Select Software Qualities"))
		b.WriteString("\n")
		b.WriteString(subtextStyle.Render("Space to toggle, Enter to confirm"))
		b.WriteString("\n\n")

		for i, choice := range availableSoftwareQualities {
			cursor := "  "
			if m.qualitiesCursor == i {
				cursor = cursorStyle.Render("> ")
			}

			checked := " "
			if _, ok := m.selectedQualities[i]; ok {
				checked = "•"
			}

			// Render row components separately
			box := ""
			if _, ok := m.selectedQualities[i]; ok {
				box = checkboxSelectedStyle.Render(fmt.Sprintf("[%s]", checked))
			} else {
				box = checkboxUnselectedStyle.Render(fmt.Sprintf("[%s]", checked))
			}

			text := choice
			if m.qualitiesCursor == i {
				text = highlightStyle.Render(text)
			}

			// Join them exactly without nesting ANSI
			line := fmt.Sprintf("%s%s %s\n", cursor, box, text)
			b.WriteString(line)
		}

		if len(m.selectedQualities) == 0 {
			b.WriteString(errorStyle.Render("\n(You must select at least one quality)"))
		}

		b.WriteString("\n")
		b.WriteString(helpStyle.Render("↑/↓: Navigate • Space: Toggle • Enter: Confirm • Esc: Quit"))

	case stateSeverities:
		b.WriteString(subtitleStyle.Render("Select Impact Severities"))
		b.WriteString("\n")
		b.WriteString(subtextStyle.Render("Space to toggle, Enter to confirm"))
		b.WriteString("\n\n")

		for i, choice := range availableSeverities {
			cursor := "  "
			if m.severitiesCursor == i {
				cursor = cursorStyle.Render("> ")
			}

			checked := " "
			if _, ok := m.selectedSeverities[i]; ok {
				checked = "•"
			}

			box := ""
			if _, ok := m.selectedSeverities[i]; ok {
				box = checkboxSelectedStyle.Render(fmt.Sprintf("[%s]", checked))
			} else {
				box = checkboxUnselectedStyle.Render(fmt.Sprintf("[%s]", checked))
			}

			text := choice
			if m.severitiesCursor == i {
				text = highlightStyle.Render(text)
			}

			line := fmt.Sprintf("%s%s %s\n", cursor, box, text)
			b.WriteString(line)
		}

		if len(m.selectedSeverities) == 0 {
			b.WriteString(errorStyle.Render("\n(You must select at least one severity)"))
		}

		b.WriteString("\n")
		b.WriteString(helpStyle.Render("↑/↓: Navigate • Space: Toggle • Enter: Confirm • Esc: Quit"))

	case stateCodePeriod:
		b.WriteString(subtitleStyle.Render("Select Code Period"))
		b.WriteString("\n")
		b.WriteString(subtextStyle.Render("Up/Down to navigate, Enter to confirm"))
		b.WriteString("\n\n")

		choices := []string{"New Code (Default)", "Overall Code"}
		for i, choice := range choices {
			cursor := "  "
			if m.codePeriodCursor == i {
				cursor = cursorStyle.Render("> ")
			}

			text := choice
			if m.codePeriodCursor == i {
				text = highlightStyle.Render(text)
			}
			b.WriteString(fmt.Sprintf("%s%s\n", cursor, text))
		}

		b.WriteString("\n")
		b.WriteString(helpStyle.Render("↑/↓: Navigate • Enter: Confirm • Esc: Quit"))

	case stateRemoveProject:
		b.WriteString(dangerActionStyle.Render("Remove Project"))
		b.WriteString("\n")
		b.WriteString(subtextStyle.Render("Select a project to remove and press Enter"))
		b.WriteString("\n\n")

		for i, proj := range m.config.Projects {
			cursor := "  "
			if m.removeProjectCursor == i {
				cursor = cursorStyle.Render("> ")
			}

			text := proj
			if m.removeProjectCursor == i {
				text = dangerActionStyle.Render(proj)
			}
			b.WriteString(fmt.Sprintf("%s%s\n", cursor, text))
		}

		b.WriteString("\n")
		b.WriteString(helpStyle.Render("↑/↓: Navigate • Enter: Remove • Esc: Cancel"))

	case stateFetching:
		b.WriteString(subtitleStyle.Render("Fetching Issues..."))
		b.WriteString("\n\n")

		spinView := fmt.Sprintf("%s Fetching issues for %s...", m.spinner.View(), highlightStyle.Render(m.projectKey))
		b.WriteString(spinView)

	case stateError:
		b.WriteString(errorStyle.Render("Error occurred"))
		b.WriteString("\n\n")
		b.WriteString(fmt.Sprintf("%v", m.fetchErr))
		b.WriteString("\n\n")
		b.WriteString(helpStyle.Render("Press r to return to menu, or q to quit."))

	case statePrompt:
		b.WriteString(subtitleStyle.Render(fmt.Sprintf("Export Successful! (%s)", m.projectKey)))
		b.WriteString("\n")
		b.WriteString(m.summaryTable.View())
		b.WriteString("\n\n")
		if m.truncated {
			b.WriteString(errorStyle.Render(fmt.Sprintf("Warning: Export capped at SonarQube's 10,000 issue limit (out of %d total).", m.total)))
			b.WriteString("\n\n")
		}
		b.WriteString(m.coverageView())
		b.WriteString("\n\n")
		if m.savedFile != "" {
			b.WriteString(successStyle.Render(fmt.Sprintf("Data saved to: %s", m.savedFile)))
		} else {
			b.WriteString(errorStyle.Render("Failed to save the output file."))
		}
		b.WriteString("\n\n")
		b.WriteString(subtextStyle.Render("What would you like to do next?"))
		b.WriteString("\n\n")

		choices := []string{"Export another project", "Exit SonarSweep"}
		for i, choice := range choices {
			cursor := "  "
			if m.promptCursor == i {
				cursor = cursorStyle.Render("> ")
			}

			text := choice
			if m.promptCursor == i {
				text = highlightStyle.Render(text)
			}
			b.WriteString(fmt.Sprintf("%s%s\n", cursor, text))
		}

		b.WriteString("\n")
		b.WriteString(helpStyle.Render("↑/↓: Navigate • Enter: Confirm • q: Quit"))
	}

	return appStyle.Render(b.String())
}

func (m model) coverageView() string {
	var b strings.Builder
	b.WriteString(subtitleStyle.Render("Test Coverage"))
	b.WriteString("\n")

	switch {
	case m.coverageErr != nil:
		b.WriteString(subtextStyle.Render(fmt.Sprintf("Coverage unavailable: %v", m.coverageErr)))
		return b.String()
	case m.coverage == nil:
		b.WriteString(subtextStyle.Render("Coverage unavailable."))
		return b.String()
	case m.coverage.Overall == nil && m.coverage.NewCode == nil:
		b.WriteString(subtextStyle.Render(m.coverage.Note))
		return b.String()
	}

	rows := []table.Row{}
	for _, r := range coverageSummaryRows(*m.coverage) {
		rows = append(rows, table.Row{r[0], r[1], r[2]})
	}
	t := table.New(
		table.WithColumns([]table.Column{
			{Title: "Metric", Width: 22},
			{Title: "Overall", Width: 14},
			{Title: "New Code", Width: 14},
		}),
		table.WithRows(rows),
		table.WithFocused(false),
		table.WithHeight(len(rows)+1),
	)
	s := table.DefaultStyles()
	s.Header = s.Header.
		BorderStyle(lipgloss.NormalBorder()).
		BorderForeground(lipgloss.Color("240")).
		BorderBottom(true).
		Bold(true)
	// Unfocused tables still highlight the cursor row; keep rows plain.
	s.Selected = lipgloss.NewStyle()
	t.SetStyles(s)
	b.WriteString(t.View())

	if gate := m.coverage.QualityGate; gate != nil {
		for _, c := range gate.Conditions {
			b.WriteString("\n")
			line := "Quality gate " + formatGateCondition(c)
			if c.Status == "ERROR" {
				b.WriteString(errorStyle.Render(line))
			} else {
				b.WriteString(successStyle.Render(line))
			}
		}
	}
	b.WriteString("\n")
	b.WriteString(helpStyle.Render("Least covered files: sonarsweep --coverage -p " + m.coverage.Project))
	return b.String()
}
