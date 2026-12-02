package main

import (
	"context"
	"errors"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"alloy/internal/nodesession"
	"alloy/node"

	"golang.org/x/mod/modfile"
	"gopkg.in/yaml.v3"
)

type nodeCreateOptions struct{ Path, Name, SDK string }

func parseNodeCreate(args []string) (nodeCreateOptions, error) {
	var options nodeCreateOptions

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--name", "--sdk":
			flag := args[i]
			if i+1 == len(args) {
				return options, fmt.Errorf("%s needs a value", flag)
			}

			i++
			if args[i] == "" || args[i] == "--name" || args[i] == "--sdk" {
				return options, fmt.Errorf("%s needs a value", flag)
			}

			if flag == "--name" {
				if options.Name != "" {
					return options, errors.New("use --name once")
				}

				options.Name = args[i]
				if err := nodesession.ValidateName(options.Name); err != nil {
					return options, err
				}
			} else {
				if options.SDK != "" {
					return options, errors.New("use --sdk once")
				}

				options.SDK = args[i]
			}
		default:
			if options.Path != "" || args[i] == "" || strings.HasPrefix(args[i], "-") {
				return options, errors.New("usage: node create <path> [--name n] [--sdk path]")
			}

			options.Path = args[i]
		}
	}

	return options, nil
}

func sdkSource(explicit string) (string, string, error) {
	inspect := func(path string) (string, string, error) {
		dir, err := projectDirectory(path)
		if err != nil {
			return "", "", err
		}

		data, err := os.ReadFile(filepath.Join(dir, "go.mod"))
		if err != nil {
			return "", "", err
		}

		module, err := modfile.Parse("go.mod", data, nil)
		if err != nil {
			return "", "", err
		}

		if module.Module == nil || module.Module.Mod.Path != "alloy" || module.Go == nil {
			return "", "", errors.New("SDK checkout must contain a go.mod for module alloy with a Go version")
		}

		if info, err := os.Stat(filepath.Join(dir, "node", "definition.go")); err != nil || !info.Mode().IsRegular() {
			return "", "", errors.New("SDK checkout must include node.LoadDefinition; update the checkout")
		}

		return dir, module.Go.Version, nil
	}
	if explicit != "" {
		return inspect(explicit)
	}

	if cwd, err := os.Getwd(); err == nil {
		for path := cwd; ; path = filepath.Dir(path) {
			if dir, version, err := inspect(path); err == nil {
				return dir, version, nil
			}

			if filepath.Dir(path) == path {
				break
			}
		}
	}
	// Local go-install builds retain their source filename. This is only a
	// checked development fallback, never an assumption for release binaries.
	if _, file, _, ok := runtime.Caller(0); ok && filepath.IsAbs(file) {
		if dir, version, err := inspect(filepath.Dir(filepath.Dir(filepath.Dir(file)))); err == nil {
			return dir, version, nil
		}
	}

	return "", "", errors.New("the Alloy SDK is currently a local module; use --sdk <alloy-checkout> to scaffold a standalone Go project")
}

func (a *app) createNodeProject(ctx context.Context, cfg config, options nodeCreateOptions) error {
	defaultLocation := options.Path == ""
	if options.Path == "" {
		name, err := a.chooseNodeName(ctx, options.Name)
		if err != nil {
			return err
		}

		options.Name = name

		options.Path = filepath.Join(a.root, "nodes", name)
		if _, err := os.Lstat(filepath.Join(a.root, "nodes", "server.json")); !errors.Is(err, os.ErrNotExist) {
			return errors.New("default nodes directory conflicts with server state; use an explicit project path")
		}
	}

	abs, err := filepath.Abs(options.Path)
	if err != nil {
		return err
	}

	name := options.Name
	if name == "" {
		name = filepath.Base(abs)
	}

	if err := nodesession.ValidateName(name); err != nil {
		return fmt.Errorf("invalid node name; supply --name: %w", err)
	}

	if info, err := os.Lstat(abs); err == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("node create path must be a new directory or an existing parent directory")
		}

		if _, err := os.Lstat(filepath.Join(abs, "node.yaml")); err == nil {
			return errors.New("this directory already has node.yaml; use node add to register the existing project")
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}

		if options.Name == "" {
			return errors.New("path is an existing directory; supply --name to create a child project or use a new destination path")
		}

		abs = filepath.Join(abs, name)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	sdk, version, err := sdkSource(options.SDK)
	if err != nil {
		return err
	}

	if err := privateDirectory(a.root); err != nil {
		return err
	}

	if defaultLocation {
		if err := privateDirectory(filepath.Join(a.root, "nodes")); err != nil {
			return err
		}
	}

	if err := os.MkdirAll(filepath.Dir(abs), 0755); err != nil {
		return err
	}

	parent, err := filepath.EvalSymlinks(filepath.Dir(abs))
	if err != nil {
		return err
	}

	dir := filepath.Join(parent, filepath.Base(abs))

	registered := nodeRegistration{Name: name, Directory: dir}
	if cfg.Name != "" {
		if err := registerNode(&cfg, registered); err != nil {
			return err
		}
	}

	definition, err := yaml.Marshal(node.Definition{Name: name, Run: &node.RunDefinition{Command: []string{"go", "run", "."}}})
	if err != nil {
		return err
	}

	module := &modfile.File{}
	if err := module.AddModuleStmt("alloy-node"); err != nil {
		return err
	}

	if err := module.AddGoStmt(version); err != nil {
		return err
	}

	if err := module.AddRequire("alloy", "v0.0.0"); err != nil {
		return err
	}

	if err := module.AddReplace("alloy", "", sdk, ""); err != nil {
		return err
	}

	goMod, err := module.Format()
	if err != nil {
		return err
	}

	main, err := format.Source([]byte(nodeMainTemplate))
	if err != nil {
		return err
	}

	files := []struct {
		name     string
		contents []byte
	}{
		{"node.yaml", definition}, {"go.mod", goMod}, {"main.go", main},
		{"README.md", []byte("# " + name + "\n\nThis is a portable Go node. `node.yaml` declares its name and launch command, never a server or credentials.\nThe Go module references a local Alloy SDK checkout. Update the replace directive if you move that checkout.\n\nCreation does not download dependencies or start code. Prepare dependencies explicitly:\n\n```sh\ngo mod tidy\n```\n\nRun with `alloy node run " + name + "`. A unique project registration selects its server; an unattached node uses the sole configured server without registering. Use `--server <name>` to resolve ambiguity. The selected server must already be running.\nRegister explicitly with `alloy <server> node add <project-path>` only if you want a persistent binding.\nAlternatively, use `go run . -server <name>` directly from this directory.\nUse `-definition <path>` to select another node.yaml.\nRegistration does not grant permissions; same-user local access is already full. Review code and launch commands before running them.\n")},
	}

	if err := os.Mkdir(dir, 0755); err != nil {
		return err
	}

	written := []string{}
	rollback := func() {
		for _, path := range written {
			_ = os.Remove(path)
		}

		_ = os.Remove(dir)
	}

	for _, file := range files {
		path := filepath.Join(dir, file.name)

		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if err != nil {
			rollback()
			return err
		}

		written = append(written, path)
		_, writeErr := f.Write(file.contents)
		closeErr := f.Close()

		if writeErr != nil {
			rollback()
			return writeErr
		}

		if closeErr != nil {
			rollback()
			return closeErr
		}
	}

	if err := a.rememberProject(registered); err != nil {
		return fmt.Errorf("project created at %s but local indexing failed: %w", dir, err)
	}

	if cfg.Name != "" {
		if err := localstateWriteConfig(a.root, cfg); err != nil {
			return fmt.Errorf("project created at %s but registration failed; retry with node add: %w", dir, err)
		}
	}

	result := nodeChange{Server: cfg.Name, Name: name, Directory: dir, Registered: cfg.Name != "", Created: true}

	return a.output(result, func() {
		fmt.Fprintf(a.out, "Created %s\n  Project  %s\n  Server   %s\n\nPrepare dependencies with go mod tidy inside the project.\nRun with alloy node run %s. No code was started.\n", name, dir, nodeServerLabel(cfg.Name), name)
	})
}

const nodeMainTemplate = `// This program owns its lifecycle; Alloy only supplies its local server connection.
package main

import (
    "context"
    "flag"
    "log"
    "os"
    "os/signal"
    "syscall"

    "alloy/node"
)

func main() {
    server := flag.String("server", os.Getenv("ALLOY_SERVER_NAME"), "CLI-managed Alloy server name (or ALLOY_SERVER_NAME)")
    path := flag.String("definition", "node.yaml", "node YAML definition")
    flag.Parse()
    if *server == "" { log.Fatal("select a server with -server or ALLOY_SERVER_NAME") }

    definition, err := node.LoadDefinition(*path)
    if err != nil { log.Fatal(err) }
    n, err := node.New(node.Config{Name: definition.Name, ServerName: *server})
    if err != nil { log.Fatal(err) }

    ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
    defer stop()
    if err := n.Run(ctx); err != nil { log.Fatal(err) }
}
`
