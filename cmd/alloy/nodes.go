package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"alloy/internal/nodesession"
	"alloy/node"
)

type nodeRegistration struct {
	Name      string `json:"name"`
	Directory string `json:"directory"`
}

type nodeChange struct {
	Server     string `json:"server"`
	Name       string `json:"name"`
	Directory  string `json:"directory"`
	Registered bool   `json:"registered"`
	Created    bool   `json:"created"`
}

func validateNodeArgs(args []string) error {
	if len(args) == 1 && args[0] == "list" {
		return nil
	}

	if len(args) == 2 && args[0] == "add" && args[1] != "" && !strings.HasPrefix(args[1], "-") {
		return nil
	}

	if len(args) == 2 && (args[0] == "remove" || args[0] == "run") {
		return nodesession.ValidateName(args[1])
	}

	if len(args) > 0 && args[0] == "create" {
		_, err := parseNodeCreate(args[1:])
		return err
	}

	return errors.New("usage: alloy <server> node create <path> [--name n] [--sdk path] | add <path> | list | run <name> | remove <name>")
}

func (a *app) nodes(ctx context.Context, cfg config, args []string) error {
	switch args[0] {
	case "create":
		options, err := parseNodeCreate(args[1:])
		if err != nil {
			return err
		}

		return a.createNodeProject(ctx, cfg, options)
	case "add":
		return a.addNode(cfg, args[1])
	case "list":
		return a.listNodes(ctx, cfg)
	case "run":
		return a.runNode(ctx, cfg, args[1])
	case "remove":
		index := slices.IndexFunc(cfg.Nodes, func(n nodeRegistration) bool { return n.Name == args[1] })
		if index < 0 {
			return fmt.Errorf("node %q is not registered", args[1])
		}

		registered := cfg.Nodes[index]

		cfg.Nodes = slices.Delete(cfg.Nodes, index, index+1)
		if err := localstateWriteConfig(a.root, cfg); err != nil {
			return err
		}

		result := nodeChange{Server: cfg.Name, Name: registered.Name, Directory: registered.Directory}

		return a.output(result, func() {
			fmt.Fprintf(a.out, "Unregistered %s. Source files and running processes were left untouched.\n", registered.Name)
		})
	}

	return errors.New("unknown node command")
}

func projectDirectory(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}

	abs, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}

	info, err := os.Stat(abs)
	if err != nil {
		return "", err
	}

	if !info.IsDir() {
		return "", errors.New("node path must be a project directory containing node.yaml")
	}

	return abs, nil
}

func registerNode(cfg *config, registered nodeRegistration) error {
	for _, existing := range cfg.Nodes {
		if existing == registered {
			return nil
		}

		if existing.Name == registered.Name {
			return fmt.Errorf("node name %q is already registered at %s", registered.Name, existing.Directory)
		}

		if existing.Directory == registered.Directory {
			return fmt.Errorf("project is already registered as %q; remove that registration before renaming", existing.Name)
		}
	}

	cfg.Nodes = append(cfg.Nodes, registered)
	sort.Slice(cfg.Nodes, func(i, j int) bool { return cfg.Nodes[i].Name < cfg.Nodes[j].Name })

	return nil
}

func (a *app) addNode(cfg config, path string) error {
	dir, err := projectDirectory(path)
	if err != nil {
		return err
	}

	definition, err := node.LoadDefinition(filepath.Join(dir, "node.yaml"))
	if err != nil {
		return fmt.Errorf("read %s: %w", filepath.Join(dir, "node.yaml"), err)
	}

	registered := nodeRegistration{Name: definition.Name, Directory: dir}
	if err := registerNode(&cfg, registered); err != nil {
		return err
	}

	if err := localstateWriteConfig(a.root, cfg); err != nil {
		return err
	}

	if err := a.rememberProject(registered); err != nil {
		return err
	}

	result := nodeChange{Server: cfg.Name, Name: definition.Name, Directory: dir, Registered: true}

	return a.output(result, func() {
		fmt.Fprintf(a.out, "Registered %s at %s. No code was changed or started.\n", definition.Name, dir)
	})
}

type listedNode struct {
	Name       string        `json:"name"`
	Directory  string        `json:"directory,omitempty"`
	Registered bool          `json:"registered"`
	Definition string        `json:"definition,omitempty"`
	Live       *bool         `json:"live"`
	Sessions   []nodeView    `json:"sessions"`
	Process    string        `json:"process"`
	Processes  []nodeProcess `json:"processes"`
}

type nodeList struct {
	Server    string       `json:"server"`
	Reachable bool         `json:"reachable"`
	Nodes     []listedNode `json:"nodes"`
}

func (a *app) nodeState(ctx context.Context, cfg config) (nodeList, error) {
	processes, err := trackedNodeProcesses(a.root, cfg)
	if err != nil {
		return nodeList{}, fmt.Errorf("read node process tracking: %w", err)
	}

	var sessions []nodeView

	reachable := control(ctx, a.root, cfg.Name, "GET", "/nodes", &sessions) == nil
	if !reachable {
		sessions = nil
	}

	result := nodeList{Server: cfg.Name, Reachable: reachable, Nodes: []listedNode{}}
	indices := make(map[string]int)

	for _, registered := range cfg.Nodes {
		n := listedNode{Name: registered.Name, Directory: registered.Directory, Registered: true, Definition: "valid", Sessions: []nodeView{}, Process: "unobserved", Processes: []nodeProcess{}}

		definition, err := node.LoadDefinition(filepath.Join(registered.Directory, "node.yaml"))
		switch {
		case errors.Is(err, os.ErrNotExist):
			n.Definition = "missing"
		case err != nil:
			n.Definition = "invalid"
		case definition.Name != registered.Name:
			n.Definition = "name changed"
		}

		if reachable {
			live := false
			n.Live = &live
		}

		indices[n.Name] = len(result.Nodes)
		result.Nodes = append(result.Nodes, n)
	}

	for _, session := range sessions {
		index, exists := indices[session.Name]
		if !exists {
			index = len(result.Nodes)
			indices[session.Name] = index
			result.Nodes = append(result.Nodes, listedNode{Name: session.Name, Sessions: []nodeView{}, Process: "unobserved", Processes: []nodeProcess{}})
		}

		live := true
		result.Nodes[index].Live = &live
		result.Nodes[index].Sessions = append(result.Nodes[index].Sessions, session)
	}

	for _, process := range processes {
		index, exists := indices[process.Name]
		if !exists {
			index = len(result.Nodes)
			indices[process.Name] = index
			n := listedNode{Name: process.Name, Directory: process.Directory, Sessions: []nodeView{}, Processes: []nodeProcess{}}

			if reachable {
				live := false
				n.Live = &live
			}

			result.Nodes = append(result.Nodes, n)
		}

		result.Nodes[index].Process = "running"
		result.Nodes[index].Processes = append(result.Nodes[index].Processes, process)
	}

	sort.Slice(result.Nodes, func(i, j int) bool { return result.Nodes[i].Name < result.Nodes[j].Name })

	return result, nil
}

func (a *app) listNodes(ctx context.Context, cfg config) error {
	result, err := a.nodeState(ctx, cfg)
	if err != nil {
		return err
	}

	return a.output(result, func() {
		if !result.Reachable {
			fmt.Fprintln(a.out, "Server unreachable; live sessions are unknown.")
		}

		for _, n := range result.Nodes {
			status := "session unknown"

			if n.Live != nil {
				if *n.Live {
					status = "● connected session"
				} else {
					status = "○ no observed session"
				}
			}

			kind := "unregistered"
			if n.Registered {
				kind = "registered; definition " + n.Definition
			}

			process := "no tracked process"
			if n.Process == "running" {
				process = fmt.Sprintf("● process running (%d)", len(n.Processes))
			}

			fmt.Fprintf(a.out, "%s  %s  %s  [%s]  %s\n", n.Name, process, status, kind, n.Directory)
		}

		if len(result.Nodes) == 0 {
			fmt.Fprintln(a.out, "No registered nodes, tracked processes, or observed connected sessions.")
		}

		if slices.ContainsFunc(result.Nodes, func(n listedNode) bool { return len(n.Sessions) > 0 }) {
			fmt.Fprintln(a.out, "Live sessions match by declared name, not verified project identity.")
		}
	})
}
