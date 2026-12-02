package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"alloy/node"
)

func (a *app) runNode(ctx context.Context, cfg config, name string) error {
	index := slices.IndexFunc(cfg.Nodes, func(n nodeRegistration) bool { return n.Name == name })
	if index < 0 {
		return fmt.Errorf("node %q is not registered", name)
	}

	registered := cfg.Nodes[index]

	return a.runProject(ctx, cfg, registered)
}

func (a *app) runProject(ctx context.Context, cfg config, registered nodeRegistration) error {
	name := registered.Name

	dir, err := projectDirectory(registered.Directory)
	if err != nil {
		return cliFailure("node_not_found", err.Error())
	}

	if dir != registered.Directory {
		return cliFailure("definition_invalid", "registered project path changed; remove and re-add the project")
	}

	definition, err := node.LoadDefinition(filepath.Join(dir, "node.yaml"))
	if err != nil {
		return cliFailure("definition_invalid", err.Error())
	}

	if definition.Name != name {
		return cliFailure("definition_invalid", "node name changed; remove and re-add the project")
	}

	if definition.Run == nil {
		return cliFailure("launch_command_missing", "node has no run.command in node.yaml")
	}

	if err := control(ctx, a.root, cfg.Name, "GET", "/nodes", nil); err != nil {
		return cliFailure("server_unreachable", fmt.Sprintf("server %q is unreachable; run %s start before running a node", cfg.Name, serverCLI(cfg.Name)))
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	cmd := exec.Command(definition.Run.Command[0], definition.Run.Command[1:]...)
	cmd.Dir = dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = a.in, a.out, a.out

	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "ALLOY_SERVER_NAME=") && !strings.HasPrefix(entry, "ALLOY_HOME=") && !strings.HasPrefix(entry, "ALLOY_SERVER_URL=") && !strings.HasPrefix(entry, "ALLOY_CLIENT_TOKEN=") {
			cmd.Env = append(cmd.Env, entry)
		}
	}

	cmd.Env = append(cmd.Env, "ALLOY_SERVER_NAME="+cfg.Name, "ALLOY_HOME="+a.root)
	if err := a.rememberProject(registered); err != nil {
		return err
	}

	return a.runTrackedNode(ctx, cfg, name, dir, cmd)
}
