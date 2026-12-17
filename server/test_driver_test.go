package server

import (
	"alloy/service"
	"context"
	"net/http"
	"testing"
)

type callbackDriver struct {
	auth  func(*http.Request) error
	login func(context.Context, service.LoginOptions) error
}

func (d callbackDriver) Inspect(context.Context) (service.Status, error) {
	return service.Status{State: "ready"}, nil
}
func (d callbackDriver) Login(ctx context.Context, options service.LoginOptions) error {
	if d.login != nil {
		return d.login(ctx, options)
	}

	return nil
}
func (d callbackDriver) Authenticate(r *http.Request) error { return d.auth(r) }
func registerTestDriver(t *testing.T, srv *Server, d callbackDriver) service.Auth {
	t.Helper()
	WithAuthDriver("test", func(service.DriverConfig) (service.Driver, error) { return d, nil })(srv)

	return service.Custom{Driver: "test"}
}
