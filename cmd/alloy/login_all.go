package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"
)

type loginOutcome struct {
	Resource string `json:"resource"`
	Status   string `json:"status"`
	Error    string `json:"error,omitempty"`
}
type loginReport struct {
	Server     string         `json:"server"`
	OK         bool           `json:"ok"`
	Results    []loginOutcome `json:"results"`
	ApplyError string         `json:"apply_error,omitempty"`
}

func (a *app) tokenFile(resource string) string {
	if a.allLogin {
		return os.Getenv("ALLOY_LOGIN_TOKEN_FILE_" + strings.ToUpper(resource))
	}

	return os.Getenv("ALLOY_LOGIN_TOKEN_FILE")
}

func (a *app) loginAll(ctx context.Context, cfg config, args []string) error {
	method := ""
	if len(args) == 2 {
		method = args[1]
	}

	login := *a
	login.allLogin = true
	report, updated, failures := authenticateAll(ctx, cfg, func(ctx context.Context, name string) error { return login.loginResource(ctx, cfg, name, method) })
	// Apply successful sign-ins together, restarting a live server at most once.
	if !slices.Equal(updated.SignedOut, cfg.SignedOut) || slices.ContainsFunc(report.Results, func(o loginOutcome) bool { return o.Status == "succeeded" }) {
		applyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()

		if err := a.saveResources(applyCtx, updated); err != nil {
			report.OK = false
			report.ApplyError = safeText(err.Error())
			failures = append(failures, fmt.Errorf("apply successful logins: %w", err))
		}
	}

	if err := a.output(report, func() {
		if len(report.Results) == 0 {
			fmt.Fprintln(a.out, "No configured services to log in to. Configure one with alloy "+cfg.Name+" login <resource>.")
		}
		for _, r := range report.Results {
			fmt.Fprintf(a.out, "%s  %s\n", r.Resource, r.Status)
			if r.Error != "" {
				fmt.Fprintf(a.out, "  %s\n", safeText(r.Error))
			}
		}
		if report.ApplyError != "" {
			fmt.Fprintf(a.out, "Configuration reload failed: %s\n", report.ApplyError)
		}
	}); err != nil {
		return err
	}

	return errors.Join(failures...)
}

// Login is explicit and sequential so a browser/password interaction cannot
// overlap another one. Cancellation stops the sequence; failures do not.
func authenticateAll(ctx context.Context, cfg config, login func(context.Context, string) error) (loginReport, config, []error) {
	report := loginReport{Server: cfg.Name, Results: []loginOutcome{}}
	failures := []error{}
	updated := cfg

	updated.SignedOut = slices.Clone(cfg.SignedOut)
	for i, name := range cfg.Resources {
		if err := ctx.Err(); err != nil {
			failures = append(failures, err)
			for _, remaining := range cfg.Resources[i:] {
				report.Results = append(report.Results, loginOutcome{Resource: remaining, Status: "canceled"})
			}

			break
		}

		err := login(ctx, name)

		outcome := loginOutcome{Resource: name, Status: "succeeded"}
		if err != nil {
			outcome.Status = "failed"
			outcome.Error = safeText(err.Error())
			failures = append(failures, fmt.Errorf("%s login: %w", name, err))
		} else {
			updated.SignedOut = slices.DeleteFunc(updated.SignedOut, func(s string) bool { return s == name })
		}

		report.Results = append(report.Results, outcome)
	}

	report.OK = len(failures) == 0

	return report, updated, failures
}
