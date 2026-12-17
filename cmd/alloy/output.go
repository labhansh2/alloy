package main

import (
	"errors"
	"fmt"

	"alloy/internal/localstate"
)

type envelope struct {
	SchemaVersion int      `json:"schema_version"`
	Kind          string   `json:"kind"`
	Data          any      `json:"data"`
	Warnings      []string `json:"warnings"`
}

type commandError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *commandError) Error() string { return e.Message }

func cliFailure(code, message string) error { return &commandError{Code: code, Message: message} }

func serverCLI(name string) string {
	if name == "node" || name == "server" || name == "definition" || name == "catalog" || name == "install" || name == "service" || name == "_supervise" || globalServerGroup(name) {
		return "alloy server " + name
	}

	return "alloy " + name
}

func errorEnvelope(err error) any {
	var failure *commandError
	if !errors.As(err, &failure) {
		failure = &commandError{Code: "command_failed", Message: err.Error()}
	}

	failure = &commandError{Code: failure.Code, Message: safeText(failure.Message)}

	return struct {
		SchemaVersion int           `json:"schema_version"`
		Kind          string        `json:"kind"`
		Error         *commandError `json:"error"`
	}{1, "error", failure}
}

func wantsHelp(args []string) bool {
	for _, arg := range args {
		if arg == "--help" || arg == "-h" {
			return true
		}
	}

	return len(args) > 0 && args[0] == "help"
}

func commandHelp(args []string, explicit bool) string {
	if len(args) > 0 && !explicit && (args[0] == "install" || args[0] == "service") {
		return "Alloy installation\n\n  alloy install [--fresh] [--server <existing-server>] [--json]\n  alloy service status [--json]\n  alloy service remove [--json]\n\nCreates a default server on a fresh setup, without login, and registers\na per-user launchd (macOS) or systemd (Linux) startup supervisor.\n--fresh replaces an unrecognized or edited startup file for this Alloy home.\nExplicit stops are remembered. Reinstall does not overwrite definitions.\nService removal stops the server but keeps configuration/credentials/binary.\n"
	}

	if len(args) > 0 && args[0] == "create" && !explicit {
		return "Alloy server creation\n\n  alloy create [path] [--name <name>] [--clean]\n\nNew servers include openai, gemini, anthropic, and codex/opencode profiles using openai. No login or harness\nexecution is initiated. Run alloy login to choose what to configure.\n--clean creates an empty server instead.\n"
	}

	if len(args) > 0 && !explicit && (authorGroup(args[0]) || args[0] == "catalog") {
		return authorHelp
	}

	if len(args) > 1 && authorGroup(args[1]) {
		return authorHelp
	}

	if len(args) > 0 && !explicit && (args[0] == "login" || args[0] == "logout" || args[0] == "services" || args[0] == "verify") {
		return "Alloy authentication\n\n  alloy login [resource|all] [--replace] [--server name]\n  alloy logout <resource> [--server name]\n  alloy verify <resource> [--server name] [--json]\n  alloy services [--server name] [--json]\n\nOnly configured resources are selected. Inspection is offline; verify explicitly contacts the configured upstream.\n"
	}

	if len(args) > 0 && args[0] == "definition" && !explicit {
		return definitionHelp
	}

	if len(args) > 0 && args[0] == "node" && !explicit {
		return "Alloy nodes\n\n  alloy node create [path] [--name n] [--sdk path]\n  alloy node list [--server name] [--details] [--json]\n  alloy node inspect <name|path> [--server name] [--json]\n  alloy node run <name|path> [--server name]\n\nNo path: create under ~/.alloy/nodes with metal-name suggestions.\nCreation never registers or executes a node. Run uses a unique registration\nor the sole configured server; ambiguity requires selection or --server.\n"
	}

	if len(args) > 1 {
		switch args[1] {
		case "resources", "providers", "http", "mcps", "harness-profiles":
			return "Alloy resource inspection\n\n  alloy <server> resources [--details] [--json]\n  alloy <server> providers|http|mcps|harness-profiles [list|inspect <name>] [--details] [--json]\n\nRead-only: no credential refresh, upstream calls, login, or execution.\n"
		case "login":
			return "Alloy resource login\n\n  alloy <server> login [resource|all] [--replace]\n\nOnly configured declarations are selected; login never changes methods or grants.\nBrowser login requires a terminal. Batch API-key files must be resource-specific:\nALLOY_LOGIN_TOKEN_FILE_<RESOURCE> (private 0600 files).\n"
		}
	}

	return help
}

func commandKind(args []string, explicit bool) string {
	if len(args) == 0 || args[0] == "list" {
		return "server.list"
	}

	if args[0] == "create" {
		return "server.list"
	}

	if args[0] == "node" && !explicit {
		if len(args) > 1 {
			return "node." + args[1]
		}

		return "node.list"
	}

	if len(args) == 1 {
		return "server.details"
	}

	category := map[string]string{"resources": "resource", "providers": "provider", "http": "http", "mcps": "mcp", "harness-profiles": "harness_profile"}[args[1]]
	if args[1] == "auth-profiles" {
		category = "auth_profile"
	}

	if category != "" {
		if authorVerb(args[2:]) {
			return category + "." + args[2]
		}

		if len(args) > 2 && args[2] == "inspect" {
			return category + ".details"
		}

		return category + ".list"
	}

	if args[1] == "node" && len(args) > 2 {
		return "node." + args[2]
	}

	if args[1] == "login" && len(args) > 2 && args[2] == "all" {
		return "server.login_all"
	}

	return "server." + args[1]
}

func validateNewServerName(name string) error {
	if name == "node" || name == "server" || name == "nodes" || name == "definition" || name == "catalog" || name == "install" || name == "service" || name == "_supervise" || globalServerGroup(name) {
		return fmt.Errorf("server name %q is reserved; choose another name (existing servers remain accessible through alloy server <name>)", name)
	}

	return localstate.ValidateName(name)
}
