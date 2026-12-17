package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	"alloy/internal/credentialstore"
	upstream "alloy/internal/http"
	"alloy/internal/serverdefinition"
	"alloy/mcp"
	"alloy/service"

	"charm.land/huh/v2"
	"golang.org/x/term"
)

type serviceView struct {
	Name         string                      `json:"name"`
	Configured   bool                        `json:"configured"`
	Auth         string                      `json:"auth"`
	SetupURL     string                      `json:"setup_url,omitempty"`
	Environment  string                      `json:"environment,omitempty"`
	Verification *service.VerificationResult `json:"verification,omitempty"`
}

func resourceSelection(cfg config, selection string) (string, error) {
	if strings.HasPrefix(selection, "auth/") {
		name := strings.TrimPrefix(selection, "auth/")
		if _, ok := cfg.Definition.Auth[name]; ok {
			for _, resource := range cfg.Definition.Resources {
				if resource.Auth != nil && resource.Auth.Profile == name {
					return name, nil
				}
			}

			return "", errors.New("auth profile is not bound to a configured resource")
		}
	}

	if r, ok := cfg.Definition.Resources[selection]; ok {
		resolved, err := cfg.Definition.Resolve()
		if err != nil {
			return "", err
		}

		r = resolved.Resources[selection]

		return r.Kind + "/" + selection, nil
	}

	return "", errors.New("select a configured resource or auth/<profile>")
}

func (a *app) services(ctx context.Context, cfg config) error {
	states, err := authStates(ctx, a.root, cfg)
	if err != nil {
		return err
	}

	views := make([]serviceView, 0, len(cfg.Resources))
	for _, name := range cfg.Resources {
		views = append(views, serviceView{Name: name, Configured: true, Auth: states[name].State, SetupURL: states[name].Setup.URL, Environment: states[name].Setup.Environment, Verification: states[name].Verification})
	}

	return a.output(views, func() {
		for _, view := range views {
			fmt.Fprintf(a.out, "%s  %s (local status, not an upstream entitlement check)\n", view.Name, view.Auth)

			if view.Verification != nil {
				fmt.Fprintf(a.out, "  Verification: %s (cached evidence only)\n", view.Verification.State)
			}

			if view.Environment != "" && view.Auth != "ready" {
				fmt.Fprintf(a.out, "  Set %s in the server's environment before starting/applying it; no managed key is saved.\n", view.Environment)
			} else if view.SetupURL != "" && view.Auth == "setup_required" {
				fmt.Fprintf(a.out, "  Create a key at %s, then run explicit login.\n", view.SetupURL)
			}
		}
	})
}

func (a *app) login(ctx context.Context, cfg config, args []string) error {
	replace := len(args) > 0 && args[len(args)-1] == "--replace"
	if replace {
		args = args[:len(args)-1]
	}

	selections := slicesForResources(cfg)

	all := len(args) == 1 && args[0] == "all"
	if len(args) == 1 && !all {
		selections = []string{args[0]}
	}

	if len(args) == 0 {
		if !a.interactive() {
			return cliFailure("setup_selection_required", "select a configured resource or login all; JSON/noninteractive setup never prompts")
		}

		states, err := authStates(ctx, a.root, cfg)
		if err != nil {
			return err
		}

		options := make([]huh.Option[string], 0, len(selections))
		chosen := []string{}

		for _, name := range selections {
			options = append(options, huh.NewOption(name+" — "+states[name].State, name))
			if states[name].State != "ready" && states[name].State != "not_required" {
				chosen = append(chosen, name)
			}
		}

		if err := huh.NewForm(huh.NewGroup(huh.NewMultiSelect[string]().Title("Set up configured resources").Options(options...).Value(&chosen))).WithInput(a.in).WithOutput(a.out).RunWithContext(ctx); err != nil {
			return err
		}

		selections = chosen
	}

	login := *a
	login.allLogin = all || len(selections) > 1
	report := loginReport{Server: cfg.Name, Results: []loginOutcome{}}
	seen := make(map[string]loginOutcome)

	var failures []error

	for _, selection := range selections {
		if err := ctx.Err(); err != nil {
			report.Results = append(report.Results, loginOutcome{Resource: selection, Status: "canceled"})
			failures = append(failures, err)

			continue
		}

		id, err := resourceSelection(cfg, selection)
		if r, exists := cfg.Definition.Resources[selection]; exists && r.Auth != nil && r.Auth.Profile != "" {
			id = r.Auth.Profile
		}

		if prior, exists := seen[id]; exists && err == nil {
			prior.Resource = selection
			if prior.Status == "succeeded" {
				prior.Status = "shared"
			}

			report.Results = append(report.Results, prior)

			continue
		}

		if err == nil {
			err = login.setupResource(ctx, cfg, selection, replace)
		}

		outcome := loginOutcome{Resource: selection, Status: "succeeded"}
		if err != nil {
			outcome.Status, outcome.Error = "failed", safeText(err.Error())
			outcome.Code = "setup_unavailable"

			var (
				commandFailure *commandError
				requirement    *mcp.SetupRequirement
			)

			if errors.As(err, &commandFailure) {
				outcome.Code = commandFailure.Code
			}

			if errors.Is(err, service.ErrSetupRequired) {
				outcome.Code = "setup_required"
			}

			if errors.Is(err, service.ErrVerificationFailed) {
				outcome.Code = "verification_failed"
			}

			if errors.As(err, &requirement) {
				outcome.Code = requirement.Code()
			}

			if ctx.Err() != nil {
				outcome.Status, outcome.Code = "canceled", "canceled"
			}

			failures = append(failures, err)
		}

		report.Results = append(report.Results, outcome)
		seen[id] = outcome
	}

	report.OK = len(failures) == 0
	if err := a.output(report, func() {
		for _, outcome := range report.Results {
			fmt.Fprintf(a.out, "%s  %s\n", outcome.Resource, outcome.Status)
			if outcome.Error != "" {
				fmt.Fprintf(a.out, "  %s\n", outcome.Error)
			}
		}
	}); err != nil {
		return err
	}

	return errors.Join(failures...)
}

func slicesForResources(cfg config) []string { return append([]string(nil), cfg.Resources...) }

func (a *app) readSetupSecret(ctx context.Context, selection string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	if path := a.tokenFile(selection); path != "" {
		data, err := credentialstore.ReadPrivateFile(path)
		if err != nil {
			return "", errors.New("cannot read protected API-key file")
		}

		return strings.TrimSpace(string(data)), nil
	}

	if !a.interactive() {
		return "", service.ErrSetupRequired
	}

	fmt.Fprintf(a.out, "%s API key (hidden): ", selection)
	value, err := term.ReadPassword(int(a.in.Fd()))
	fmt.Fprintln(a.out)

	return strings.TrimSpace(string(value)), err
}

func (a *app) openSetupBrowser(ctx context.Context, link string) error {
	if !a.interactive() {
		return service.ErrSetupRequired
	}

	authorization, err := url.Parse(link)
	if err != nil {
		return errors.New("invalid browser authorization URL")
	}

	if authorization.Query().Has("id_token_hint") {
		fmt.Fprintln(a.out, "Continue authorization in your browser.")
	} else {
		fmt.Fprintln(a.out, "Authorize on this machine: "+link)
	}

	return upstream.OpenBrowser(ctx, link)
}

func (a *app) logout(ctx context.Context, cfg config, selection string) error {
	id, err := resourceSelection(cfg, selection)
	if err != nil {
		return err
	}

	live, err := daemonRunning(ctx, a.root, cfg.Name)
	if err != nil {
		return err
	}

	var affected []string
	if live {
		err = controlValue(ctx, a.root, cfg.Name, "POST", "/auth/logout", setupSelection{Selection: id, Revision: definitionRevision(cfg.Definition)}, &affected)
	} else {
		srv, composeErr := compose(cfg)
		if composeErr != nil {
			return composeErr
		}

		affected, err = srv.LogoutAuth(ctx, id)
	}

	if err != nil {
		return err
	}

	return a.output(map[string]any{"affected": affected}, func() {
		fmt.Fprintf(a.out, "Removed local credentials for %s; upstream authority was not revoked.\n", selection)
	})
}

func (a *app) verify(ctx context.Context, cfg config, selection string) error {
	id, err := resourceSelection(cfg, selection)
	if err != nil {
		return err
	}

	if !strings.HasPrefix(id, "http/") && !strings.HasPrefix(id, "provider/") {
		return cliFailure("invalid_arguments", "verify selects one HTTP/provider resource, not an auth profile or MCP")
	}

	live, err := daemonRunning(ctx, a.root, cfg.Name)
	if err != nil {
		return err
	}

	var result service.VerificationResult
	if live {
		err = controlValue(ctx, a.root, cfg.Name, "POST", verifyManagementPath, setupSelection{Selection: id, Revision: definitionRevision(cfg.Definition)}, &result)
	} else {
		srv, composeErr := compose(cfg)
		if composeErr != nil {
			return composeErr
		}

		result, err = srv.VerifyAuth(ctx, id)
	}

	if err != nil && result.State == "" {
		return err
	}

	if outputErr := a.output(result, func() { fmt.Fprintf(a.out, "%s  %s (configured operation only)\n", selection, result.State) }); outputErr != nil {
		return outputErr
	}

	if result.State != "verified" {
		return cliFailure("verification_failed", "configured upstream operation did not establish access")
	}

	return nil
}

func selectionAuth(cfg config, selection string) serverdefinition.Auth {
	resolved, _ := cfg.Definition.Resolve()
	if strings.HasPrefix(selection, "auth/") {
		return resolved.Auth[strings.TrimPrefix(selection, "auth/")]
	}

	if r, exists := resolved.Resources[selection]; exists && r.Auth != nil {
		if r.Auth.Profile != "" {
			return resolved.Auth[r.Auth.Profile]
		}

		return *r.Auth
	}

	return serverdefinition.Auth{}
}

// Keep environment lookup scoped to explicit protected-input references; keys
// are never accepted as argument values or written into the definition.
func (a *app) tokenFile(resource string) string {
	name := strings.NewReplacer("-", "_", ".", "_", "/", "_").Replace(strings.ToUpper(resource))
	if path := os.Getenv("ALLOY_LOGIN_TOKEN_FILE_" + name); path != "" {
		return path
	}

	if !a.allLogin {
		return os.Getenv("ALLOY_LOGIN_TOKEN_FILE")
	}

	return ""
}
