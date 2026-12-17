package openai

import (
	"context"
	"errors"

	upstream "alloy/internal/http"
	"alloy/internal/provider/openai/siwc"
	"alloy/service"
)

// SIWCDriver is the trusted factory name used by WithSIWC and the CLI.
const SIWCDriver = siwc.DriverName

// WithSIWC selects Sign in with ChatGPT plan usage. Embedded servers must
// register NewSIWCDriver under SIWCDriver and supply managed storage.
func WithSIWC() Option { return WithAuth(service.Custom{Driver: SIWCDriver}) }

// NewSIWCDriver constructs the trusted driver for Sign in with ChatGPT.
func NewSIWCDriver(config service.DriverConfig) (service.Driver, error) {
	driver, err := siwc.New(config.Endpoint, config.Store)
	if err != nil {
		return nil, err
	}

	return siwcDriver{driver}, nil
}

type siwcDriver struct{ *siwc.Driver }

func (d siwcDriver) Inspect(ctx context.Context) (service.Status, error) {
	state, err := d.Driver.Inspect(ctx)
	return service.Status{State: state, Setup: service.Setup{Method: SIWCDriver}}, err
}

func (d siwcDriver) Login(ctx context.Context, options service.LoginOptions) error {
	open := options.OpenBrowser
	if open == nil {
		open = upstream.OpenBrowser
	}

	err := d.Driver.Login(ctx, options.Replace, open)
	if errors.Is(err, upstream.ErrLoginRequired) {
		return service.ErrSetupRequired
	}

	return err
}
