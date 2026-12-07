package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"

	"alloy/internal/localstate"
	"alloy/internal/serverdefinition"
)

type authorResult struct {
	Server    string `json:"server"`
	Group     string `json:"group"`
	Name      string `json:"name"`
	Action    string `json:"action"`
	OK        bool   `json:"ok"`
	Saved     bool   `json:"saved"`
	Applied   bool   `json:"applied"`
	Restarted bool   `json:"restarted"`
	Unchanged bool   `json:"unchanged"`
	Revision  string `json:"revision"`
	Error     string `json:"error,omitempty"`
}

// saveCandidate is shared by whole-file configuration and CLI edits. No
// credentials/setup are inspected; all validation precedes the atomic write.
// The caller holds operation.lock, and manual-edit conflicts are checked again.
func (a *app) saveCandidate(cfg config, candidate serverdefinition.Definition) (config, error) {
	data, err := json.Marshal(candidate)
	if err != nil {
		return config{}, cliFailure("definition_invalid", "cannot encode candidate definition")
	}

	d, err := serverdefinition.Decode(bytes.NewReader(data))
	if err != nil {
		return config{}, cliFailure("definition_invalid", err.Error())
	}

	if d.Name != cfg.Name {
		return config{}, cliFailure("definition_invalid", "candidate name must match the registered server")
	}

	updated := configFromDefinition(d, cfg.Account)

	updated.Nodes, updated.KnownAuth = cfg.Nodes, cfg.KnownAuth
	if _, err := compose(updated); err != nil {
		return config{}, cliFailure("definition_invalid", err.Error())
	}

	current, err := readConfig(a.root, cfg.Name)
	if err != nil {
		return config{}, err
	}

	if current.Account != cfg.Account || definitionRevision(current.Definition) != definitionRevision(cfg.Definition) {
		return config{}, cliFailure("definition_conflict", "definition changed during validation; retry the edit")
	}

	dir, err := localstate.Directory(a.root, cfg.Name)
	if err != nil {
		return config{}, err
	}

	if err := localstate.WriteJSON(filepath.Join(dir, "server.json"), d); err != nil {
		return config{}, err
	}

	return updated, nil
}

func (a *app) author(ctx context.Context, cfg config, group string, args []string) error {
	op, err := parseAuthorArgs(group, args)
	if err != nil {
		return err
	}

	encoded, _ := json.Marshal(cfg.Definition)

	var d serverdefinition.Definition
	if err := json.Unmarshal(encoded, &d); err != nil {
		return err
	}

	name := op.name
	if op.has("name") {
		name = op.one("name")
	}

	var (
		before, after any
		exists        bool
	)

	switch group {
	case "harness-profiles":
		previous, found := d.HarnessProfiles[name]
		before, exists = previous, found

		if op.verb == "remove" {
			delete(d.HarnessProfiles, name)
		} else {
			if op.verb == "add" {
				previous = serverdefinition.Harness{}
			}

			h, err := op.harness(previous)
			if err != nil {
				return cliFailure("definition_invalid", err.Error())
			}

			if d.HarnessProfiles == nil {
				d.HarnessProfiles = make(map[string]serverdefinition.Harness)
			}

			d.HarnessProfiles[name], after = h, h
		}
	case "auth-profiles":
		previous, found := d.Auth[name]
		before, exists = previous, found

		if op.verb == "remove" {
			delete(d.Auth, name)
		} else {
			var base *serverdefinition.Auth
			if found && op.verb != "add" {
				base = &previous
			}

			auth, err := op.authentication(base)
			if err != nil {
				return cliFailure("definition_invalid", err.Error())
			}

			if auth == nil {
				return cliFailure("definition_invalid", "an auth profile needs an explicit --auth driver")
			}

			if d.Auth == nil {
				d.Auth = make(map[string]serverdefinition.Auth)
			}

			d.Auth[name], after = *auth, *auth
		}
	default:
		previous, found := d.Resources[name]

		before, exists = previous, found
		if found {
			resolved, _ := cfg.Definition.Resolve()

			kind := resolved.Resources[name].Kind
			if group != "resources" && group != map[string]string{"provider": "providers", "http": "http", "mcp": "mcps"}[kind] {
				return cliFailure("resource_not_found", "resource belongs to a different group")
			}
		}

		if op.verb == "remove" {
			delete(d.Resources, name)
		} else {
			if op.verb == "add" {
				previous = serverdefinition.Resource{}
			}

			_, resource, err := op.resource(previous)
			if err != nil {
				return cliFailure("definition_invalid", err.Error())
			}

			d.Resources[name], after = resource, resource
		}
	}

	if !exists && op.verb != "add" {
		return cliFailure("resource_not_found", "no configured entry with that name")
	}

	if exists && op.verb == "add" && !reflect.DeepEqual(before, after) {
		return cliFailure("resource_already_exists", "entry already exists; use update for explicit changes")
	}

	live, err := daemonRunning(ctx, a.root, cfg.Name)
	if err != nil {
		return err
	}

	if live {
		var running serverView
		if err := control(ctx, a.root, cfg.Name, "GET", "/status", &running); err != nil {
			return err
		}

		if running.AppliedRevision != definitionRevision(cfg.Definition) {
			return cliFailure("definition_pending", "apply or resolve pending manual edits before CLI authoring")
		}
	}

	result := authorResult{Server: cfg.Name, Group: group, Name: name, Action: op.verb, OK: true, Revision: definitionRevision(cfg.Definition)}
	if reflect.DeepEqual(cfg.Definition, d) {
		result.Unchanged = true
		result.Applied = live

		return a.authorOutput(result)
	}

	updated, err := a.saveCandidate(cfg, d)
	if err != nil {
		return err
	}

	result.Saved, result.Revision = true, definitionRevision(updated.Definition)

	if live {
		if err := stop(ctx, a.root, cfg.Name); err != nil {
			return a.authorFailure(result, err)
		}

		if err := startConfig(ctx, a.root, updated); err != nil {
			return a.authorFailure(result, err)
		}

		result.Applied, result.Restarted = true, true
	}

	return a.authorOutput(result)
}

func (a *app) authorOutput(result authorResult) error {
	return a.output(result, func() {
		if result.Unchanged {
			fmt.Fprintln(a.out, "No configuration changes.")
			return
		}

		fmt.Fprintf(a.out, "%s %s: %s\n", result.Group, result.Name, result.Action)

		if result.Restarted {
			fmt.Fprintln(a.out, "Applied by restarting the server; resolve existing SDK bindings again. No login was initiated.")
		} else {
			fmt.Fprintln(a.out, "Saved; server remains stopped. Changes take effect on start. No login was initiated.")
		}
	})
}

func (a *app) authorFailure(result authorResult, cause error) error {
	result.OK = false

	result.Error = "Definition saved but activation failed; inspect status and restore an accepted snapshot if needed."
	if err := a.output(result, func() { fmt.Fprintln(a.out, result.Error) }); err != nil {
		return errors.Join(cause, err)
	}

	return cause
}
