package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"alloy/internal/credentialstore"
	"alloy/internal/localstate"
	"alloy/internal/nodesession"
	"alloy/node"

	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
)

var metalNames = []string{"iron", "copper", "silver", "gold", "titanium", "platinum", "nickel", "cobalt", "tungsten", "zinc", "aluminium", "palladium", "rhodium", "osmium", "iridium", "vanadium", "chromium", "tin", "bismuth", "niobium", "tantalum", "zirconium"}

func nodeServerLabel(server string) string {
	if server == "" {
		return "unattached"
	}

	return server + " (registered)"
}

func (a *app) chooseNodeName(ctx context.Context, explicit string) (string, error) {
	available := func(name string) bool {
		_, err := os.Lstat(filepath.Join(a.root, "nodes", name))
		return errors.Is(err, os.ErrNotExist)
	}

	validate := func(name string) error {
		if name == "." || name == ".." {
			return errors.New("node name must not be a directory traversal segment")
		}

		return nodesession.ValidateName(name)
	}
	if explicit != "" {
		if err := validate(explicit); err != nil {
			return "", err
		}

		if !available(explicit) {
			return "", fmt.Errorf("node destination %q already exists", explicit)
		}

		return explicit, nil
	}

	choices := []string{}

	for _, name := range metalNames {
		if available(name) {
			choices = append(choices, name)
		}
	}

	if len(choices) == 0 {
		choices = append(choices, "copper-"+randomSuffix())
	}

	if !a.interactive() {
		return choices[0], nil
	}

	m := newNamePrompt(choices, filepath.Join(a.root, "nodes"), available)
	m.title = "Name your node"
	m.validate = validate
	m.input.CharLimit = 128

	result, err := tea.NewProgram(m, tea.WithContext(ctx), tea.WithInput(a.in), tea.WithOutput(a.out)).Run()
	if err != nil {
		return "", err
	}

	final := result.(namePrompt)
	if final.canceled {
		return "", errors.New("node creation canceled")
	}

	return final.chosen, nil
}

func readProjects(root string) ([]nodeRegistration, error) {
	data, err := credentialstore.ReadPrivateFile(filepath.Join(root, "nodes.json"))
	if errors.Is(err, os.ErrNotExist) {
		return []nodeRegistration{}, nil
	}

	if err != nil {
		return nil, err
	}

	var projects []nodeRegistration
	if err := json.Unmarshal(data, &projects); err != nil {
		return nil, err
	}

	for _, project := range projects {
		if nodesession.ValidateName(project.Name) != nil || !filepath.IsAbs(project.Directory) {
			return nil, errors.New("invalid local node project index")
		}
	}

	return projects, nil
}

func (a *app) rememberProject(project nodeRegistration) error {
	if err := privateDirectory(a.root); err != nil {
		return err
	}

	l, err := lock(filepath.Join(a.root, "nodes.lock"))
	if err != nil {
		return err
	}
	defer l.Unlock()

	projects, err := readProjects(a.root)
	if err != nil {
		return err
	}

	i := slices.IndexFunc(projects, func(p nodeRegistration) bool { return p.Directory == project.Directory })
	if i < 0 {
		projects = append(projects, project)
	} else {
		projects[i] = project
	}

	sort.Slice(projects, func(i, j int) bool { return projects[i].Directory < projects[j].Directory })

	return localstate.WriteJSON(filepath.Join(a.root, "nodes.json"), projects)
}

type nodeProjectView struct {
	Name                string                      `json:"name"`
	Directory           string                      `json:"directory"`
	Definition          string                      `json:"definition"`
	Servers             []string                    `json:"servers"`
	Instances           []nodeProcess               `json:"instances"`
	Run                 *node.RunDefinition         `json:"run,omitempty"`
	SessionObservations []projectSessionObservation `json:"session_observations,omitempty"`
}

type projectSessionObservation struct {
	Server    string     `json:"server"`
	Reachable bool       `json:"reachable"`
	MatchedBy string     `json:"matched_by"`
	Sessions  []nodeView `json:"sessions"`
}

func (a *app) observeProjectSessions(ctx context.Context, projects []nodeProjectView, all []config, server string) {
	for _, cfg := range all {
		if server != "" && cfg.Name != server {
			continue
		}

		var sessions []nodeView

		reachable := control(ctx, a.root, cfg.Name, "GET", "/nodes", &sessions) == nil
		if !reachable {
			sessions = nil
		}

		for i := range projects {
			observation := projectSessionObservation{Server: cfg.Name, Reachable: reachable, MatchedBy: "declared_name_not_verified_project_identity", Sessions: []nodeView{}}
			for _, s := range sessions {
				if s.Name == projects[i].Name {
					observation.Sessions = append(observation.Sessions, s)
				}
			}

			projects[i].SessionObservations = append(projects[i].SessionObservations, observation)
		}
	}
}

func (a *app) projectInventory() ([]nodeProjectView, []config, error) {
	all, err := configs(a.root)
	if err != nil {
		return nil, nil, err
	}

	known, err := readProjects(a.root)
	if err != nil {
		return nil, nil, err
	}

	byPath := map[string]*nodeProjectView{}

	add := func(p nodeRegistration) *nodeProjectView {
		if existing := byPath[p.Directory]; existing != nil {
			return existing
		}

		v := &nodeProjectView{Name: p.Name, Directory: p.Directory, Definition: "valid", Servers: []string{}, Instances: []nodeProcess{}}
		byPath[p.Directory] = v

		return v
	}
	for _, p := range known {
		add(p)
	}

	for _, cfg := range all {
		for _, p := range cfg.Nodes {
			v := add(p)
			v.Servers = append(v.Servers, cfg.Name)
		}

		processes, err := trackedNodeProcesses(a.root, cfg)
		if err != nil {
			return nil, nil, err
		}

		for _, p := range processes {
			v := add(nodeRegistration{Name: p.Name, Directory: p.Directory})
			v.Instances = append(v.Instances, p)
		}
	}

	result := []nodeProjectView{}

	for _, v := range byPath {
		definition, err := node.LoadDefinition(filepath.Join(v.Directory, "node.yaml"))
		switch {
		case errors.Is(err, os.ErrNotExist):
			v.Definition = "missing"
		case err != nil:
			v.Definition = "invalid"
		default:
			v.Name = definition.Name
			v.Run = definition.Run
		}

		sort.Strings(v.Servers)
		result = append(result, *v)
	}

	sort.Slice(result, func(i, j int) bool {
		if result[i].Name == result[j].Name {
			return result[i].Directory < result[j].Directory
		}

		return result[i].Name < result[j].Name
	})

	return result, all, nil
}

func parseNodeSelection(args []string) ([]string, string, error) {
	filtered := []string{}
	server := ""

	for i := 0; i < len(args); i++ {
		if args[i] == "--server" {
			if server != "" || i+1 == len(args) {
				return nil, "", errors.New("use --server <name> once")
			}

			i++

			server = args[i]
			if err := localstate.ValidateName(server); err != nil {
				return nil, "", err
			}
		} else {
			filtered = append(filtered, args[i])
		}
	}

	return filtered, server, nil
}

func validateGlobalNodeArgs(args []string) error {
	args, server, err := parseNodeSelection(args)
	if err != nil {
		return err
	}

	if len(args) == 0 {
		return nil
	}

	switch args[0] {
	case "create":
		if server != "" {
			return errors.New("node create does not select a server; register separately with alloy <server> node add <path>")
		}

		_, err := parseNodeCreate(args[1:])

		return err
	case "list":
		if len(args) == 1 {
			return nil
		}
	case "run", "inspect":
		if len(args) == 2 && args[1] != "" && !strings.HasPrefix(args[1], "--") {
			return nil
		}
	}

	return errors.New("usage: alloy node create [path] [--name n] [--sdk path] | list [--server name] | inspect|run <name|path> [--server name]")
}

func (a *app) choose(ctx context.Context, title string, choices []string) (string, error) {
	if len(choices) == 1 {
		return choices[0], nil
	}

	if !a.interactive() {
		return "", cliFailure("node_reference_ambiguous", title+"; specify a project path or --server")
	}

	var selected string

	options := make([]huh.Option[string], 0, len(choices))
	for _, choice := range choices {
		options = append(options, huh.NewOption(choice, choice))
	}

	err := huh.NewForm(huh.NewGroup(huh.NewSelect[string]().Title(title).Options(options...).Value(&selected))).WithInput(a.in).WithOutput(a.out).RunWithContext(ctx)

	return selected, err
}

func (a *app) resolveProject(ctx context.Context, ref string, projects []nodeProjectView, server string) (nodeProjectView, error) {
	// Explicit paths never compete with display names.
	if filepath.IsAbs(ref) || strings.ContainsAny(ref, "/\\") || ref == "." || ref == ".." {
		return projectAtPath(ref)
	}

	candidates := []nodeProjectView{}

	for _, p := range projects {
		if p.Name == ref {
			candidates = append(candidates, p)
		}
	}
	// Prefer a matching binding when names collide, but allow a unique project
	// to run on an explicitly selected server without registering it there.
	if server != "" && len(candidates) > 1 {
		bound := []nodeProjectView{}

		for _, p := range candidates {
			if slices.Contains(p.Servers, server) {
				bound = append(bound, p)
			}
		}

		if len(bound) > 0 {
			candidates = bound
		}
	}

	if info, err := os.Stat(ref); err == nil && info.IsDir() {
		p, err := projectAtPath(ref)
		if err != nil {
			if len(candidates) == 0 {
				return nodeProjectView{}, err
			}
		} else if !slices.ContainsFunc(candidates, func(v nodeProjectView) bool { return v.Directory == p.Directory }) {
			candidates = append(candidates, p)
		}
	}

	if len(candidates) == 0 {
		return nodeProjectView{}, cliFailure("node_not_found", "node not found; provide a project path or create one with alloy node create")
	}

	if len(candidates) == 1 {
		return candidates[0], nil
	}

	choices := []string{}
	for _, p := range candidates {
		choices = append(choices, p.Directory)
	}

	chosen, err := a.choose(ctx, "Several projects use this node name", choices)
	if err != nil {
		return nodeProjectView{}, err
	}

	for _, p := range candidates {
		if p.Directory == chosen {
			return p, nil
		}
	}

	return nodeProjectView{}, errors.New("no project selected")
}

func projectAtPath(path string) (nodeProjectView, error) {
	dir, err := projectDirectory(path)
	if err != nil {
		return nodeProjectView{}, cliFailure("node_not_found", err.Error())
	}

	d, err := node.LoadDefinition(filepath.Join(dir, "node.yaml"))
	if err != nil {
		return nodeProjectView{}, cliFailure("definition_invalid", err.Error())
	}

	return nodeProjectView{Name: d.Name, Directory: dir, Definition: "valid", Servers: []string{}, Instances: []nodeProcess{}, Run: d.Run}, nil
}

func (a *app) resolveServer(ctx context.Context, p nodeProjectView, all []config, explicit string) (config, string, error) {
	if explicit != "" {
		for _, cfg := range all {
			if cfg.Name == explicit {
				return cfg, "explicit", nil
			}
		}

		return config{}, "", cliFailure("server_not_found", "selected server is not configured")
	}

	candidates := []config{}

	for _, cfg := range all {
		if slices.ContainsFunc(cfg.Nodes, func(n nodeRegistration) bool { return n.Directory == p.Directory }) {
			candidates = append(candidates, cfg)
		}
	}

	reason := "registration"

	if len(candidates) == 0 {
		candidates = all
		reason = "sole_configured_server"
	}

	if len(candidates) == 0 {
		return config{}, "", cliFailure("server_not_found", "no configured server; create one with alloy create")
	}

	if len(candidates) == 1 {
		return candidates[0], reason, nil
	}

	if !a.interactive() {
		return config{}, "", cliFailure("server_selection_required", "several servers are available; use --server <name>")
	}

	choices := []string{}
	for _, cfg := range candidates {
		choices = append(choices, cfg.Name)
	}

	name, err := a.choose(ctx, "Select a server for this run (does not register the node)", choices)
	if err != nil {
		return config{}, "", err
	}

	for _, cfg := range candidates {
		if cfg.Name == name {
			return cfg, "interactive_selection", nil
		}
	}

	return config{}, "", errors.New("no server selected")
}

func (a *app) globalNodes(ctx context.Context, args []string) error {
	args, server, err := parseNodeSelection(args)
	if err != nil {
		return err
	}

	if len(args) == 0 {
		args = []string{"list"}
	}

	if args[0] == "create" {
		options, err := parseNodeCreate(args[1:])
		if err != nil {
			return err
		}

		return a.createNodeProject(ctx, config{}, options)
	}

	projects, all, err := a.projectInventory()
	if err != nil {
		return err
	}

	if server != "" && !slices.ContainsFunc(all, func(c config) bool { return c.Name == server }) {
		return cliFailure("server_not_found", "selected server is not configured")
	}

	if args[0] == "list" {
		if server != "" {
			projects = slices.DeleteFunc(projects, func(p nodeProjectView) bool {
				return !slices.Contains(p.Servers, server) && !slices.ContainsFunc(p.Instances, func(i nodeProcess) bool { return i.Server == server })
			})
		}

		if a.details {
			a.observeProjectSessions(ctx, projects, all, server)
		}

		return a.output(projects, func() {
			if len(projects) == 0 {
				fmt.Fprintln(a.out, "No known node projects. Create one with alloy node create.")
			}

			counts := map[string]int{}
			for _, p := range projects {
				counts[p.Name]++
			}

			for _, p := range projects {
				fmt.Fprint(a.out, renderProject(p, a.details || counts[p.Name] > 1))
			}
		})
	}

	p, err := a.resolveProject(ctx, args[1], projects, server)
	if err != nil {
		return err
	}
	// Enrich explicit-path references with known bindings and observed instances.
	for _, known := range projects {
		if known.Directory == p.Directory {
			p = known
			break
		}
	}

	if args[0] == "inspect" {
		observed := []nodeProjectView{p}
		a.observeProjectSessions(ctx, observed, all, server)
		p = observed[0]

		return a.output(p, func() { fmt.Fprint(a.out, renderProject(p, true)) })
	}

	cfg, _, err := a.resolveServer(ctx, p, all, server)
	if err != nil {
		return err
	}

	return a.runProject(ctx, cfg, nodeRegistration{Name: p.Name, Directory: p.Directory})
}

func renderProject(p nodeProjectView, details bool) string {
	servers := "unattached"
	if len(p.Servers) > 0 {
		servers = strings.Join(p.Servers, ", ")
	}

	var b strings.Builder
	fmt.Fprintf(&b, "%s\n  Servers    %s\n  Instances  %d running\n", safeText(p.Name), safeText(servers), len(p.Instances))

	if p.Definition != "valid" {
		fmt.Fprintf(&b, "  Definition %s\n", p.Definition)
	}

	for _, i := range p.Instances {
		fmt.Fprintf(&b, "    %s · PID %d\n", i.Server, i.PID)
	}

	if details {
		fmt.Fprintf(&b, "  Project    %s\n  Definition %s\n", safeText(p.Directory), p.Definition)

		if p.Run != nil {
			encoded, _ := json.Marshal(safeOutput(p.Run))
			fmt.Fprintf(&b, "  Run        %s\n", encoded)
		}

		for _, observation := range p.SessionObservations {
			state := "unknown (server unreachable)"
			if observation.Reachable {
				state = fmt.Sprintf("%d observed by declared name", len(observation.Sessions))
			}

			fmt.Fprintf(&b, "  Sessions   %s · %s\n", observation.Server, state)
		}
	}

	return b.String()
}
