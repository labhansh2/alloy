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
	"strings"

	"alloy/internal/credentialstore"
	"alloy/internal/localstate"
	"alloy/internal/serverdefinition"

	"charm.land/lipgloss/v2"
	"golang.org/x/term"
)

const help = `Alloy — personal local intelligence

Overview
  alloy                              live overview (TTY); first use starts a server
  alloy list [--json]                 static grouped server summary
  alloy <server> [--details]          focus or inspect a server

Servers
  alloy install [--fresh] [--server name]  initialize and enable persistent startup
  alloy service status|remove        inspect/remove startup service; retain data
  alloy create [path] [--name n] [--clean]
                                      provider/profile defaults; --clean: empty
  alloy <server> start|stop|status
  alloy <server> configure <file>      validate and save; does not apply
  alloy <server> apply                 validate, then restart
  alloy <server> delete [--yes]
  alloy definition validate <file>    validate JSON without applying it
  alloy definition schema             print editor JSON Schema

Nodes
  alloy node create [path] [--name n] [--sdk path]
  alloy node list [--server name] [--details]
  alloy node inspect <name|path> [--server name]
  alloy node run <name|path> [--server name]
  alloy <server> node add <path>      register explicitly; no execution
  alloy <server> node remove <name>   unregister; leave source and processes

Resources
  alloy catalog                       supported integrations; no registration
  alloy providers add openai [--name alias] [--server name]
  alloy http|mcps add <name> --endpoint <url> [auth options]
  alloy harness-profiles add <name> --harness codex --provider <resource>
  alloy <group> update|remove <name>   CLI-owned definition edits; see --help
  alloy <server> resources [--details]
  alloy <server> providers|http|mcps|harness-profiles [list|inspect <name>]
  alloy <server> services             local auth status, no upstream requests
  alloy <server> login [resource|all] [--replace]
  alloy <server> logout <resource>
  alloy <server> verify <resource>

Use --help on a group for more detail; --json returns a versioned document.
Pathless nodes use ~/.alloy/nodes and metal-name suggestions. Custom names work.
Tab cycles names · Enter accepts · type your own. ALLOY_HOME overrides ~/.alloy/.
Node creation never registers or runs code. Run selects a unique binding or the
sole configured server; --server resolves ambiguity without registering.
Same-user credentials must not be copied to containers or remote machines.
`

type app struct {
	root       string
	in         *os.File
	out        io.Writer
	json       bool
	details    bool
	kind       string
	emitted    bool
	allLogin   bool
	warnings   []string
	managerRun managerRunner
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

	if !explicitServer && len(args) > 0 && args[0] == "definition" {
		return a.definitions(args[1:])
	}

	if !explicitServer && len(args) > 0 && args[0] == "catalog" {
		return a.catalog(args[1:])
	}

	if !explicitServer && len(args) > 0 && args[0] == "install" {
		options, err := parseInstallArgs(args[1:])
		if err != nil {
			return err
		}

		if err := supportedOS(); err != nil {
			return err
		}

		return a.install(ctx, options)
	}

	if !explicitServer && len(args) > 0 && args[0] == "service" {
		if len(args) != 2 || args[1] != "status" && args[1] != "remove" {
			return cliFailure("invalid_arguments", "usage: alloy service status|remove [--json]")
		}

		return a.service(ctx, args[1])
	}

	globalGroup, globalServer := "", ""

	var globalArgs []string

	if !explicitServer && len(args) > 0 && globalServerGroup(args[0]) {
		globalGroup = args[0]

		groupArgs, selected, err := splitServerOption(args[1:])
		if err != nil {
			return err
		}

		normalized := append([]string{"selected", globalGroup}, groupArgs...)
		if err := validateCommand(normalized); err != nil {
			return err
		}

		globalArgs, globalServer = groupArgs, selected
	}

	if len(args) == 2 && args[0] == "_serve" {
		return serve(ctx, root, args[1])
	}

	if !explicitServer && len(args) == 2 && args[0] == "_supervise" {
		return supervise(ctx, root, args[1], out)
	}

	if err := supportedOS(); err != nil {
		return err
	}

	// Validate commands before first-use side effects.
	if globalGroup != "" {
		// Already validated before server selection or any first-use effects.
	} else if !explicitServer && len(args) > 0 && args[0] == "node" {
		if err := validateGlobalNodeArgs(args[1:]); err != nil {
			return err
		}
	} else if err := validateCommand(args); err != nil {
		return err
	}

	if info, err := os.Lstat(root); err == nil {
		if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
			return errors.New("alloy root must be private (0700), not a symlink")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	if globalGroup != "" {
		name, err := a.selectAuthorServer(ctx, globalServer)
		if err != nil {
			return err
		}

		args = append([]string{name, globalGroup}, globalArgs...)
		explicitServer = true
		a.kind = commandKind(args, true)
	}

	if !explicitServer && len(args) > 0 && args[0] == "node" {
		return a.globalNodes(ctx, args[1:])
	}

	if len(args) == 0 || args[0] == "list" {
		all, err := configs(root)
		if err != nil {
			return err
		}

		_, initializedErr := os.Lstat(filepath.Join(root, "initialized.json"))
		if initializedErr != nil && !errors.Is(initializedErr, os.ErrNotExist) {
			return initializedErr
		}

		if len(all) == 0 && errors.Is(initializedErr, os.ErrNotExist) {
			if err := a.create(ctx, createOptions{}, true); err != nil {
				return err
			}
		}

		if len(args) == 0 && a.interactive() && !a.details {
			return a.dashboard(ctx, "")
		}

		return a.list(ctx)
	}

	if args[0] == "create" {
		options, err := parseCreateArgs(args[1:])
		if err != nil {
			return err
		}

		if err := a.create(ctx, options, false); err != nil {
			return err
		}

		return a.list(ctx)
	}

	// A malformed manual edit must not prevent stopping or observing the
	// already-running daemon. These operations use protected runtime state.
	if len(args) == 2 && (args[1] == "stop" || args[1] == "status") {
		if args[1] == "status" {
			return a.status(ctx, args[0])
		}

		dir, err := localstate.Directory(root, args[0])
		if err != nil {
			return err
		}

		operation, err := lock(filepath.Join(dir, "operation.lock"))
		if err != nil {
			return err
		}
		defer operation.Unlock()

		return stopExplicitly(ctx, root, args[0])
	}

	cfg, err := readConfig(root, args[0])
	if err != nil {
		var failure *commandError
		if errors.As(err, &failure) {
			return err
		}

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
	case "apply":
		return a.apply(ctx, cfg)
	case "configure":
		return a.configure(ctx, cfg, args[2])
	case "stop":
		err = stop(ctx, root, cfg.Name)
	case "status":
		return a.status(ctx, cfg.Name)
	case "node":
		return a.nodes(ctx, cfg, args[2:])
	case "services":
		return a.services(ctx, cfg)
	case "resources", "providers", "http", "mcps", "harness-profiles", "auth-profiles":
		if authorVerb(args[2:]) {
			return a.author(ctx, cfg, args[1], args[2:])
		}

		return a.inspectResources(ctx, cfg, args[1], args[2:])
	case "login":
		return a.login(ctx, cfg, args[2:])
	case "logout":
		return a.logout(ctx, cfg, args[2])
	case "verify":
		return a.verify(ctx, cfg, args[2])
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
		_, err := parseCreateArgs(args[1:])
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
	case "start", "stop", "status", "services", "apply":
		if len(args) == 2 {
			return nil
		}
	case "node":
		return validateNodeArgs(args[2:])
	case "configure":
		if len(args) == 3 && args[2] != "" {
			return nil
		}
	case "resources", "providers", "http", "mcps", "harness-profiles", "auth-profiles":
		if authorVerb(args[2:]) {
			_, err := parseAuthorArgs(args[1], args[2:])
			return err
		}

		return validateResourceArgs(args[1], args[2:])
	case "logout", "verify":
		if len(args) == 3 && args[2] != "" && !strings.HasPrefix(args[2], "-") {
			return nil
		}
	case "login":
		if len(args) == 2 {
			return nil
		}

		if len(args) == 3 && args[2] != "" && !strings.HasPrefix(args[2], "-") || len(args) == 4 && args[2] != "" && !strings.HasPrefix(args[2], "-") && args[3] == "--replace" {
			return nil
		}
	}

	return errors.New("unknown command or arguments; run alloy --help")
}

func mutatesServer(args []string) bool {
	if authorGroup(args[1]) && authorVerb(args[2:]) {
		return true
	}

	switch args[1] {
	case "start", "stop", "apply", "configure", "login", "logout":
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

func (a *app) create(ctx context.Context, options createOptions, onlyIfFirst bool) error {
	path, name := options.Path, options.Name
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

	account := rand.Text()

	definition := newServerDefinition(name, options.Clean)
	if _, err := compose(configFromDefinition(definition, account)); err != nil {
		return err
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
	if err := localstate.WriteJSON(filepath.Join(dir, "state.json"), privateConfig{Version: 1, Name: name, Account: account}); err != nil {
		return err
	}

	if err := localstate.WriteJSON(filepath.Join(dir, "server.json"), definition); err != nil {
		return err
	}

	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("*\n!server.json\n!.gitignore\n"), 0600); err != nil {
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
		return json.NewEncoder(a.out).Encode(envelope{SchemaVersion: 1, Kind: a.kind, Data: safeOutput(value), Warnings: append([]string{}, a.warnings...)})
	}

	text()

	return nil
}

type serverView struct {
	Name              string `json:"name"`
	Live              bool   `json:"live"`
	Directory         string `json:"directory"`
	AppliedRevision   string `json:"applied_revision,omitempty"`
	Pending           bool   `json:"pending"`
	DefinitionInvalid bool   `json:"definition_invalid"`
	ExplicitlyStopped bool   `json:"explicitly_stopped"`
}

func (a *app) view(ctx context.Context, name string) serverView {
	dir, _ := localstate.Directory(a.root, name)
	view := serverView{Name: name, Directory: dir}
	view.ExplicitlyStopped, _ = explicitlyStopped(a.root, name)

	var running serverView
	if control(ctx, a.root, name, "GET", "/status", &running) == nil {
		view.Live, view.AppliedRevision = true, running.AppliedRevision
	} else if data, err := credentialstore.ReadPrivateFile(filepath.Join(dir, "last-applied.json")); err == nil {
		var applied serverdefinition.Definition
		if json.Unmarshal(data, &applied) == nil && applied.SchemaVersion == serverdefinition.Version {
			view.AppliedRevision = definitionRevision(applied)
		}
	}

	cfg, err := readConfig(a.root, name)
	if err != nil {
		view.DefinitionInvalid = true
	} else {
		view.Pending = definitionRevision(cfg.Definition) != view.AppliedRevision
	}

	return view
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

	if s.DefinitionInvalid {
		fmt.Fprintln(a.out, "  Definition is invalid; the running revision was not changed.")
	} else if s.Pending {
		fmt.Fprintln(a.out, "  Definition changes are pending; run apply to activate them.")
	}
}

func (a *app) list(ctx context.Context) error {
	views, err := a.overview(ctx, "")
	if err != nil {
		return err
	}

	a.warnings = loginWarnings(views)

	return a.output(views, func() { fmt.Fprint(a.out, renderOverview(views, a.details)) })
}

func (a *app) status(ctx context.Context, name string) error {
	dir, err := localstate.Directory(a.root, name)
	if err != nil {
		return err
	}

	if _, err := credentialstore.ReadPrivateFile(filepath.Join(dir, "state.json")); err != nil {
		return cliFailure("server_not_found", "server identity not found; recreate unsupported old configurations")
	}

	v := a.view(ctx, name)

	return a.output(v, func() { a.printServer(v) })
}
