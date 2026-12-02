package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"alloy/internal/localstate"

	"charm.land/lipgloss/v2"
	"golang.org/x/term"
)

const help = `Alloy — personal local intelligence

Overview
  alloy                              live overview (TTY); first use starts a server
  alloy list [--json]                 static grouped server summary
  alloy <server> [--details]          focus or inspect a server

Servers
  alloy create [path] [--name n]      alloy-name suggestions; default: ~/.alloy/
  alloy <server> start|stop|status
  alloy <server> delete [--yes]

Nodes
  alloy node create [path] [--name n] [--sdk path]
  alloy node list [--server name] [--details]
  alloy node inspect <name|path> [--server name]
  alloy node run <name|path> [--server name]
  alloy <server> node add <path>      register explicitly; no execution
  alloy <server> node remove <name>   unregister; leave source and processes

Resources
  alloy <server> resources [--details]
  alloy <server> providers|mcps|harness-profiles [list|inspect <name>]
  alloy <server> services             explicit credential checks, not readiness
  alloy <server> login [resource|all] [--method browser|token]
  alloy <server> logout <resource>

Use --help on a group for more detail; --json returns a versioned document.
Pathless nodes use ~/.alloy/nodes and metal-name suggestions. Custom names work.
Tab cycles names · Enter accepts · type your own. ALLOY_HOME overrides ~/.alloy/.
Node creation never registers or runs code. Run selects a unique binding or the
sole configured server; --server resolves ambiguity without registering.
Same-user credentials must not be copied to containers or remote machines.
`

type app struct {
	root     string
	in       *os.File
	out      io.Writer
	json     bool
	details  bool
	kind     string
	emitted  bool
	allLogin bool
}

// Run executes one CLI invocation. The executable owns signals and exit codes.
func Run(ctx context.Context, args []string, in *os.File, out io.Writer) (resultErr error) {
	root, err := localstate.Root()
	if err != nil {
		return err
	}

	a := &app{root: root, in: in, out: out}

	defer func() {
		if resultErr != nil && a.json && !a.emitted {
			_ = json.NewEncoder(out).Encode(errorEnvelope(resultErr))
		}
	}()

	filtered := make([]string, 0, len(args))
	for _, arg := range args {
		if arg == "--json" {
			a.json = true
		} else if arg == "--details" {
			a.details = true
		} else {
			filtered = append(filtered, arg)
		}
	}

	args = filtered

	explicitServer := len(args) > 0 && args[0] == "server"
	if explicitServer {
		if len(args) < 2 {
			return cliFailure("server_not_found", "usage: alloy server <name> [command]")
		}

		args = args[1:]
	}

	a.kind = commandKind(args, explicitServer)
	if a.json && (len(args) >= 2 && args[0] == "node" && args[1] == "run" && !explicitServer || len(args) >= 3 && args[1] == "node" && args[2] == "run") {
		return errors.New("node run streams process output; --json is not supported")
	}

	if wantsHelp(args) {
		a.kind = "help"
		text := commandHelp(args, explicitServer)

		return a.output(map[string]string{"usage": text}, func() { fmt.Fprint(out, text) })
	}

	if len(args) == 2 && args[0] == "_serve" {
		return serve(ctx, root, args[1])
	}

	if err := supportedOS(); err != nil {
		return err
	}

	// Validate commands before first-use side effects.
	if !explicitServer && len(args) > 0 && args[0] == "node" {
		if err := validateGlobalNodeArgs(args[1:]); err != nil {
			return err
		}
	} else if err := validateCommand(args); err != nil {
		return err
	}

	if info, err := os.Lstat(root); err == nil {
		if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
			return errors.New("Alloy root must be private (0700), not a symlink")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	if !explicitServer && len(args) > 0 && args[0] == "node" {
		return a.globalNodes(ctx, args[1:])
	}

	all, err := configs(root)
	if err != nil {
		return err
	}

	_, initializedErr := os.Lstat(filepath.Join(root, "initialized.json"))
	if initializedErr != nil && !errors.Is(initializedErr, os.ErrNotExist) {
		return initializedErr
	}

	if len(all) == 0 && errors.Is(initializedErr, os.ErrNotExist) && (len(args) == 0 || args[0] == "list") {
		if err := a.create(ctx, "", "", true); err != nil {
			return err
		}
	}

	if len(args) == 0 || args[0] == "list" {
		if len(args) == 0 && a.interactive() && !a.details {
			return a.dashboard(ctx, "")
		}

		return a.list(ctx)
	}

	if args[0] == "create" {
		path, name, err := parseCreateArgs(args[1:])
		if err != nil {
			return err
		}

		if err := a.create(ctx, path, name, false); err != nil {
			return err
		}

		return a.list(ctx)
	}

	cfg, err := readConfig(root, args[0])
	if err != nil {
		return cliFailure("server_not_found", fmt.Sprintf("server %q: %v", args[0], err))
	}

	if len(args) == 1 {
		if a.interactive() && !a.details {
			return a.dashboard(ctx, cfg.Name)
		}

		return a.inspectServer(ctx, cfg)
	}

	if args[1] == "delete" {
		return a.deleteServer(ctx, cfg, len(args) == 3)
	}

	l, err := lock(filepath.Join(root, "cli.lock"))
	if err != nil {
		return err
	}

	if err := l.Unlock(); err != nil {
		return err
	}

	if mutatesServer(args) {
		account := cfg.Account

		dir, err := localstate.Directory(root, cfg.Name)
		if err != nil {
			return err
		}

		operation, err := lock(filepath.Join(dir, "operation.lock"))
		if err != nil {
			return err
		}
		defer operation.Unlock()

		cfg, err = readConfig(root, args[0])
		if err != nil {
			return err
		}

		if cfg.Account != account {
			return errors.New("server was replaced while waiting; retry the command")
		}
	}

	switch args[1] {
	case "start":
		err = start(ctx, root, cfg.Name)
	case "stop":
		err = stop(ctx, root, cfg.Name)
	case "status":
		return a.status(ctx, cfg.Name)
	case "node":
		return a.nodes(ctx, cfg, args[2:])
	case "services":
		return a.services(ctx, cfg)
	case "resources", "providers", "mcps", "harness-profiles":
		return a.inspectResources(ctx, cfg, args[1], args[2:])
	case "login":
		return a.login(ctx, cfg, args[2:])
	case "logout":
		return a.logout(ctx, cfg, args[2])
	}

	if err != nil {
		return err
	}

	return a.status(ctx, cfg.Name)
}

func validateCommand(args []string) error {
	if len(args) == 0 {
		return nil
	}

	if args[0] == "list" && len(args) == 1 {
		return nil
	}

	if args[0] == "create" {
		_, _, err := parseCreateArgs(args[1:])
		return err
	}

	if len(args) == 1 {
		return localstate.ValidateName(args[0])
	}

	if len(args) < 2 {
		return errors.New("expected a command; run alloy --help")
	}

	switch args[1] {
	case "delete":
		if len(args) == 2 || (len(args) == 3 && args[2] == "--yes") {
			return nil
		}
	case "start", "stop", "status", "services":
		if len(args) == 2 {
			return nil
		}
	case "node":
		return validateNodeArgs(args[2:])
	case "resources", "providers", "mcps", "harness-profiles":
		return validateResourceArgs(args[1], args[2:])
	case "logout":
		if len(args) == 3 && knownResource(args[2]) {
			return nil
		}
	case "login":
		if len(args) == 2 {
			return nil
		}

		if (knownResource(args[2]) || args[2] == "all") && (len(args) == 3 || (len(args) == 5 && args[3] == "--method" && (args[4] == "token" || args[4] == "browser"))) {
			return nil
		}
	}

	return errors.New("unknown command or arguments; run alloy --help")
}

func mutatesServer(args []string) bool {
	switch args[1] {
	case "start", "stop", "login", "logout":
		return true
	case "node":
		return args[2] != "list" && args[2] != "run"
	default:
		return false
	}
}

func (a *app) interactive() bool {
	return !a.json && a.in != nil && term.IsTerminal(int(a.in.Fd())) && a.out == os.Stdout && term.IsTerminal(int(os.Stdout.Fd()))
}

func (a *app) create(ctx context.Context, path, name string, onlyIfFirst bool) error {
	base := a.root

	if path != "" {
		absolute, err := filepath.Abs(path)
		if err != nil {
			return err
		}

		base = absolute
	}

	locations, err := localstate.Locations(a.root)
	if err != nil {
		return err
	}

	available := func(candidate string) bool {
		if locations[candidate] != "" {
			return false
		}

		for _, dir := range []string{filepath.Join(a.root, candidate), filepath.Join(base, candidate)} {
			if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
				return false
			}
		}

		return true
	}

	if name == "" {
		suggestion := suggestedName()
		for !available(suggestion) {
			suggestion = suggestedName() + "-" + randomSuffix()
		}

		if a.interactive() {
			choices := []string{suggestion}

			for _, label := range alloyNames {
				candidate := normalizeName(label)
				if candidate != suggestion && available(candidate) {
					choices = append(choices, candidate)
				}
			}

			name, err = a.promptName(ctx, choices, base, available)
			if err != nil {
				// No directories or lock files have been created yet. Remove an
				// existing empty default root, but never its contents or parents.
				_ = os.Remove(a.root)
				return err
			}
		}

		if name == "" {
			name = suggestion
		}
	}

	if err := validateNewServerName(name); err != nil {
		return err
	}

	if err := privateDirectory(a.root); err != nil {
		return err
	}

	l, err := lock(filepath.Join(a.root, "cli.lock"))
	if err != nil {
		return err
	}
	defer l.Unlock()

	if onlyIfFirst {
		if _, err := os.Lstat(filepath.Join(a.root, "initialized.json")); err == nil {
			return nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}

		existing, err := configs(a.root)
		if err != nil {
			return err
		}

		if len(existing) > 0 {
			return nil
		}
	}
	// The registry may have changed while the user was choosing a name.
	locations, err = localstate.Locations(a.root)
	if err != nil {
		return err
	}

	if !available(name) {
		return fmt.Errorf("server name %q is already in use", name)
	}

	dir := filepath.Join(base, name)
	if base != a.root {
		if err := os.MkdirAll(base, 0755); err != nil {
			return err
		}
	}

	if err := os.Mkdir(dir, 0700); err != nil {
		return fmt.Errorf("create server: %w", err)
	}
	// Ignore only this new server directory, never the user's project root.
	if err := localstate.WriteJSON(filepath.Join(dir, "server.json"), config{Name: name, Account: rand.Text(), Resources: []string{}}); err != nil {
		return err
	}

	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("*\n"), 0600); err != nil {
		return err
	}

	if base != a.root {
		locations[name] = dir
		if err := localstate.WriteJSON(filepath.Join(a.root, "locations.json"), locations); err != nil {
			return err
		}
	}

	if err := localstate.WriteJSON(filepath.Join(a.root, "initialized.json"), true); err != nil {
		return err
	}

	return start(ctx, a.root, name)
}

func (a *app) output(value any, text func()) error {
	if a.json {
		a.emitted = true
		return json.NewEncoder(a.out).Encode(envelope{SchemaVersion: 1, Kind: a.kind, Data: safeOutput(value), Warnings: []string{}})
	}

	text()

	return nil
}

type serverView struct {
	Name      string `json:"name"`
	Live      bool   `json:"live"`
	Directory string `json:"directory"`
}

func (a *app) view(ctx context.Context, name string) serverView {
	dir, _ := localstate.Directory(a.root, name)
	return serverView{Name: name, Directory: dir, Live: control(ctx, a.root, name, "GET", "/status", nil) == nil}
}

func (a *app) printServer(s serverView) {
	label := "○ stopped"
	if s.Live {
		label = "● live"
	}

	if a.interactive() && s.Live {
		label = lipgloss.NewStyle().Foreground(lipgloss.Color("42")).Render(label)
	}

	fmt.Fprintf(a.out, "%s  %s  %s\n", label, s.Name, s.Directory)
}

func (a *app) list(ctx context.Context) error {
	views, err := a.overview(ctx, "")
	if err != nil {
		return err
	}

	return a.output(views, func() { fmt.Fprint(a.out, renderOverview(views, a.details)) })
}

func (a *app) status(ctx context.Context, name string) error {
	v := a.view(ctx, name)
	return a.output(v, func() { a.printServer(v) })
}
