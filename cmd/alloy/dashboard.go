package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type overviewMsg struct {
	views    []serverOverview
	projects []nodeProjectView
	err      error
}

type overviewTick time.Time

type detailMsg struct{ key, text string }

type overviewRow struct {
	key, label, hint       string
	depth                  int
	expandable             bool
	server, category, name string
	data                   any
}

type overviewModel struct {
	app                   *app
	ctx                   context.Context
	cancel                context.CancelFunc
	server                string
	views                 []serverOverview
	projects              []nodeProjectView
	rows                  []overviewRow
	expanded              map[string]bool
	selected              int
	width, height         int
	loading               bool
	err                   error
	detailKey, detailText string
	detailOffset          int
	help                  bool
	color                 bool
}

func (a *app) dashboard(ctx context.Context, server string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	m := newOverviewModel(a, ctx, server)
	m.cancel = cancel

	_, err := tea.NewProgram(m, tea.WithContext(ctx), tea.WithInput(a.in), tea.WithOutput(a.out)).Run()
	if ctx.Err() != nil && errors.Is(err, tea.ErrProgramKilled) {
		return nil
	}

	return err
}

func newOverviewModel(a *app, ctx context.Context, server string) overviewModel {
	return overviewModel{app: a, ctx: ctx, server: server, expanded: map[string]bool{}, width: 80, height: 24, loading: true, color: colorsEnabled()}
}

func (m overviewModel) load() tea.Cmd {
	return func() tea.Msg {
		views, err := m.app.overview(m.ctx, m.server)
		if err != nil {
			return overviewMsg{err: err}
		}

		projects, _, err := m.app.projectInventory()

		return overviewMsg{views: views, projects: projects, err: err}
	}
}

func overviewTimer() tea.Cmd {
	return tea.Tick(2*time.Second, func(t time.Time) tea.Msg { return overviewTick(t) })
}

func (m overviewModel) Init() tea.Cmd { return tea.Batch(m.load(), overviewTimer()) }

func (m *overviewModel) rebuild() {
	selectedKey := ""
	if m.selected < len(m.rows) {
		selectedKey = m.rows[m.selected].key
	}

	m.rows = nil
	for _, v := range m.views {
		key := "server:" + v.Name
		if _, seen := m.expanded[key]; !seen {
			m.expanded[key] = true
			m.expanded[key+":nodes"] = true
		}

		state := "○ stopped / unreachable"
		if v.Live {
			state = "● running"
		}

		m.rows = append(m.rows, overviewRow{key: key, label: v.Name + "  " + state, expandable: true, server: v.Name, data: v, hint: "d details · " + serverCLI(v.Name) + " --details"})
		if !m.expanded[key] {
			continue
		}

		for _, g := range []struct {
			kind, label string
			entries     []resourceView
		}{{"providers", "Providers", v.Resources.Providers}, {"http", "HTTP connections", v.Resources.HTTP}, {"mcps", "MCP connections", v.Resources.MCPs}, {"harness-profiles", "Harness profiles", v.Resources.HarnessProfiles}, {"auth-profiles", "Auth profiles", v.Resources.AuthProfiles}} {
			gkey := key + ":" + g.kind

			m.rows = append(m.rows, overviewRow{key: gkey, label: fmt.Sprintf("%s  %d", g.label, len(g.entries)), depth: 1, expandable: true, server: v.Name, category: g.kind, data: g.entries, hint: "Enter expand · " + serverCLI(v.Name) + " " + g.kind})
			if !m.expanded[gkey] {
				continue
			}

			for _, r := range g.entries {
				label := r.Name
				if r.Auth != "" {
					label += " · " + r.Auth
				}

				m.rows = append(m.rows, overviewRow{key: gkey + ":" + r.Name, label: label, depth: 2, server: v.Name, category: g.kind, name: r.Name, data: r, hint: "d details · " + serverCLI(v.Name) + " " + g.kind + " inspect " + r.Name})
			}
		}

		ckey := key + ":supported"

		m.rows = append(m.rows, overviewRow{key: ckey, label: fmt.Sprintf("Supported integrations  %d", len(v.Resources.Supported)), depth: 1, expandable: true, server: v.Name, data: v.Resources.Supported, hint: "Enter expand · alloy catalog (support is not authentication)"})
		if m.expanded[ckey] {
			for _, entry := range v.Resources.Supported {
				state := "not configured"
				if entry.Configured != nil && *entry.Configured {
					state = "configured"
				}

				m.rows = append(m.rows, overviewRow{key: ckey + ":" + entry.ID, label: entry.ID + " · " + state, depth: 2, server: v.Name, data: entry, hint: "d support details · alloy catalog"})
			}
		}

		nkey := key + ":nodes"

		m.rows = append(m.rows, overviewRow{key: nkey, label: fmt.Sprintf("Nodes  %d", len(v.Nodes)), depth: 1, expandable: true, server: v.Name, data: v.Nodes, hint: "Enter expand · alloy node list --server " + v.Name})
		if m.expanded[nkey] {
			for _, n := range v.Nodes {
				state := "○ no tracked process"
				if n.Process == "running" {
					state = fmt.Sprintf("● running · %d", len(n.Processes))
				} else if n.Live != nil && *n.Live {
					state = "● session connected"
				}

				if !n.Registered {
					state += " · unregistered"
				}

				hint := "d observed session details"
				if n.Directory != "" {
					hint = fmt.Sprintf("d details · alloy node inspect %q", n.Directory)
				}

				m.rows = append(m.rows, overviewRow{key: nkey + ":" + n.Name, label: n.Name + "  " + state, depth: 2, server: v.Name, name: n.Name, data: n, hint: hint})
			}
		}
	}

	if m.server == "" {
		unattached := []nodeProjectView{}

		for _, p := range m.projects {
			if len(p.Servers) == 0 && len(p.Instances) == 0 {
				unattached = append(unattached, p)
			}
		}

		if len(unattached) > 0 {
			key := "unattached"

			m.rows = append(m.rows, overviewRow{key: key, label: fmt.Sprintf("Unattached nodes  %d", len(unattached)), expandable: true, data: unattached, hint: "Enter expand · alloy node list"})
			if m.expanded[key] {
				for _, p := range unattached {
					m.rows = append(m.rows, overviewRow{key: key + ":" + p.Directory, label: p.Name, depth: 1, name: p.Name, data: p, hint: fmt.Sprintf("d details · alloy node inspect %q", p.Directory)})
				}
			}
		}
	}

	for i, r := range m.rows {
		if r.key == selectedKey {
			m.selected = i
			break
		}
	}

	if m.selected >= len(m.rows) {
		m.selected = max(0, len(m.rows)-1)
	}
}

func (m overviewModel) detail(row overviewRow) tea.Cmd {
	return func() tea.Msg {
		data := row.data
		if row.category != "" && row.name != "" {
			cfg, err := readConfig(m.app.root, row.server)
			if err != nil {
				return detailMsg{row.key, safeText(err.Error())}
			}

			groups := resourceCatalog(cfg, true)
			m.app.annotateAuth(m.ctx, cfg, &groups)

			entries := groups.Providers
			if row.category == "http" {
				entries = groups.HTTP
			}

			if row.category == "mcps" {
				entries = groups.MCPs
			}

			if row.category == "harness-profiles" {
				entries = groups.HarnessProfiles
			}

			if row.category == "auth-profiles" {
				entries = groups.AuthProfiles
			}

			for _, v := range entries {
				if v.Name == row.name {
					data = v
					break
				}
			}
		}

		encoded, _ := json.MarshalIndent(safeOutput(data), "", "  ")

		return detailMsg{row.key, string(encoded)}
	}
}

func (m overviewModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
	case overviewMsg:
		m.loading = false

		m.err = msg.err
		if msg.err == nil {
			m.views = msg.views
			m.projects = msg.projects
			m.rebuild()
		}
	case detailMsg:
		if msg.key == m.detailKey {
			m.detailText = msg.text
		}
	case overviewTick:
		if !m.loading {
			m.loading = true
			return m, tea.Batch(m.load(), overviewTimer())
		}

		return m, overviewTimer()
	case tea.KeyPressMsg:
		switch msg.String() {
		case "q", "ctrl+c":
			if m.cancel != nil {
				m.cancel()
			}

			return m, tea.Quit
		case "?":
			m.help = !m.help
		case "esc":
			m.detailKey = ""
			m.detailText = ""
			m.help = false
		case "up", "k":
			if m.detailKey != "" {
				m.detailOffset = max(0, m.detailOffset-1)
			} else {
				m.selected = max(0, m.selected-1)
			}
		case "down", "j":
			if m.detailKey != "" {
				m.detailOffset = min(max(0, len(strings.Split(m.detailText, "\n"))-1), m.detailOffset+1)
			} else {
				m.selected = min(max(0, len(m.rows)-1), m.selected+1)
			}
		case "r":
			if !m.loading {
				m.loading = true
				return m, m.load()
			}
		case "enter", "right", "l":
			if len(m.rows) > 0 {
				r := m.rows[m.selected]
				if r.expandable {
					if msg.String() == "enter" {
						m.expanded[r.key] = !m.expanded[r.key]
					} else {
						m.expanded[r.key] = true
					}

					m.rebuild()
				} else {
					m.detailKey = r.key
					m.detailOffset = 0
					m.detailText = "Loading details…"

					return m, m.detail(r)
				}
			}
		case "left", "h":
			m.detailKey = ""
			if len(m.rows) > 0 {
				r := m.rows[m.selected]
				if r.expandable && m.expanded[r.key] {
					m.expanded[r.key] = false
					m.rebuild()
				} else {
					for i := m.selected - 1; i >= 0; i-- {
						if m.rows[i].depth < r.depth {
							m.selected = i
							break
						}
					}
				}
			}
		case "d":
			if len(m.rows) > 0 {
				r := m.rows[m.selected]
				m.detailKey = r.key
				m.detailOffset = 0
				m.detailText = "Loading details…"

				return m, m.detail(r)
			}
		}
	}

	return m, nil
}

func (m overviewModel) View() tea.View {
	var b strings.Builder

	title := "Alloy"
	if m.server != "" {
		title += " / " + safeText(m.server)
	}

	if m.color {
		title = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("80")).Render(title)
	}

	fmt.Fprintf(&b, "%s\n\n", title)

	warnings := loginWarnings(m.views)
	for _, warning := range warnings {
		fmt.Fprintln(&b, safeText(warning))
	}

	if m.err != nil {
		fmt.Fprintf(&b, "Could not refresh: %s\n", safeText(m.err.Error()))
	}

	if len(m.rows) == 0 {
		if m.loading {
			b.WriteString("Loading…\n")
		} else {
			b.WriteString("No servers configured. Use alloy create.\n")
		}
	}

	available := max(1, m.height-7-len(warnings))
	if m.detailKey != "" {
		available = max(1, available/2)
	}

	start := max(0, m.selected-available+1)
	for i := start; i < min(len(m.rows), start+available); i++ {
		r := m.rows[i]

		prefix := "  "
		if i == m.selected {
			prefix = "› "
		}

		toggle := "  "
		if r.expandable {
			toggle = "▸ "
			if m.expanded[r.key] {
				toggle = "▾ "
			}
		}

		line := prefix + strings.Repeat("  ", r.depth) + toggle + safeText(r.label)

		line = ansi.Truncate(line, max(1, m.width-1), "…")
		if m.color && i == m.selected {
			line = lipgloss.NewStyle().Foreground(lipgloss.Color("80")).Bold(true).Render(line)
		}

		b.WriteString(line + "\n")
	}

	if m.detailKey != "" {
		b.WriteString("\nDetails  ·  ↑/↓ scroll · Esc to close\n")

		lines := strings.Split(m.detailText, "\n")

		offset := min(m.detailOffset, max(0, len(lines)-1))
		for _, line := range lines[offset:min(len(lines), offset+max(1, m.height-available-10))] {
			b.WriteString(ansi.Truncate(line, max(1, m.width-1), "…") + "\n")
		}
	}

	if m.help {
		b.WriteString("\n↑/↓ select · Enter expand · ← collapse · d details\nRead-only view. Resource inspection never starts login or execution.\n")
	}

	if len(m.rows) > 0 {
		b.WriteString("\n" + ansi.Truncate(safeText(m.rows[m.selected].hint), max(1, m.width-1), "…") + "\n")
	}

	b.WriteString("↑/↓ navigate · Enter expand · d details · r refresh · ? help · q quit\n")

	lines := strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, max(1, m.width-1), "…")
	}

	if len(lines) > m.height && m.height > 0 {
		lines = append(lines[:max(0, m.height-1)], ansi.Truncate("q quit · ↑/↓ navigate · d details", max(1, m.width-1), "…"))
	}

	view := tea.NewView(strings.Join(lines, "\n") + "\n")
	view.AltScreen = true

	return view
}
