package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"alloy/internal/localstate"
	"alloy/internal/serverdefinition"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
)

type createOptions struct {
	Path, Name string
	Clean      bool
}

// Defaults are explicit authored declarations, never hidden runtime resources.
// Each new server gets fresh maps and its own managed credential namespace.
func newServerDefinition(name string, clean bool) serverdefinition.Definition {
	d := serverdefinition.Definition{SchemaVersion: serverdefinition.Version, Name: name, Access: serverdefinition.Access{Mode: "same_user"}, Resources: map[string]serverdefinition.Resource{}}
	if clean {
		return d
	}

	d.Resources = map[string]serverdefinition.Resource{
		"openai":     {Use: "alloy.openai"},
		"openai-key": {Kind: "provider", Adapter: "openai", Auth: &serverdefinition.Auth{Driver: "api_key"}},
		"gemini":     {Kind: "provider", Adapter: "google", Auth: &serverdefinition.Auth{Driver: "api_key"}},
		"anthropic":  {Kind: "provider", Adapter: "anthropic", Auth: &serverdefinition.Auth{Driver: "api_key"}},
	}
	d.HarnessProfiles = map[string]serverdefinition.Harness{
		"codex":    {Provider: "openai", Codex: &serverdefinition.CodexOptions{}},
		"opencode": {Provider: "openai", OpenCode: &serverdefinition.OpenCodeOptions{Model: "gpt-6-luna", API: "openai-responses"}},
	}

	return d
}

func parseCreateArgs(args []string) (createOptions, error) {
	var options createOptions

	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--clean":
			if options.Clean {
				return options, errors.New("create: use --clean once")
			}

			options.Clean = true
		case args[i] == "--name":
			if options.Name != "" || i+1 == len(args) {
				return options, errors.New("create: use --name <server-name> once")
			}

			i++

			options.Name = args[i]
			if err := localstate.ValidateName(options.Name); err != nil {
				return options, err
			}
		case strings.HasPrefix(args[i], "-"):
			return options, fmt.Errorf("create: unknown option %q", args[i])
		default:
			if options.Path != "" || args[i] == "" {
				return options, errors.New("usage: alloy create [path] [--name <server-name>] [--clean]")
			}

			options.Path = args[i]
		}
	}

	return options, nil
}

type namePrompt struct {
	input     textinput.Model
	names     []string
	index     int
	base      string
	available func(string) bool
	chosen    string
	err       error
	canceled  bool
	title     string
	validate  func(string) error
}

func newNamePrompt(names []string, base string, available func(string) bool) namePrompt {
	input := textinput.New()
	input.Placeholder = names[0]
	input.CharLimit = 63
	input.SetWidth(50)
	input.SetVirtualCursor(true)
	input.Focus()

	return namePrompt{input: input, names: names, base: base, available: available, title: "Name your Alloy server", validate: validateNewServerName}
}

func (m namePrompt) Init() tea.Cmd { return m.input.Focus() }

func (m namePrompt) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if key, ok := msg.(tea.KeyPressMsg); ok {
		switch key.String() {
		case "ctrl+c", "esc":
			m.canceled = true
			return m, tea.Quit
		case "tab", "shift+tab":
			if m.input.Value() != "" {
				return m, nil
			}

			delta := 1
			if key.String() == "shift+tab" {
				delta = len(m.names) - 1
			}

			m.index = (m.index + delta) % len(m.names)
			m.input.Placeholder = m.names[m.index]
			m.err = nil

			return m, nil
		case "enter":
			name := m.input.Value()
			if name == "" {
				name = m.names[m.index]
			}

			m.err = m.validate(name)
			if m.err == nil && !m.available(name) {
				m.err = errors.New("that name is already in use")
			}

			if m.err != nil {
				return m, nil
			}

			m.chosen = name

			return m, tea.Quit
		}
	}

	var cmd tea.Cmd

	m.input, cmd = m.input.Update(msg)

	return m, cmd
}

func (m namePrompt) View() tea.View {
	hint := "Tab: next name · Enter: accept · type your own name"
	if m.input.Value() != "" {
		hint = "Enter: use name · Ctrl+C: cancel"
	}

	text := m.title + "\n\n" + m.input.View() + "\n\n" + hint + "\nLocation: " + m.base + "\n"
	if m.err != nil {
		text += "\n" + m.err.Error() + "\n"
	}

	return tea.NewView(text)
}

func (a *app) promptName(ctx context.Context, choices []string, base string, available func(string) bool) (string, error) {
	m := newNamePrompt(choices, base, available)

	result, err := tea.NewProgram(m, tea.WithContext(ctx), tea.WithInput(a.in), tea.WithOutput(a.out)).Run()
	if err != nil {
		return "", err
	}

	final := result.(namePrompt)
	if final.canceled {
		return "", errors.New("server creation canceled")
	}

	return final.chosen, nil
}
