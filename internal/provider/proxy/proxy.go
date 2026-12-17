// Package proxy preserves provider forwarding while sharing the fixed-upstream
// HTTP engine. Provider authentication policy remains outside the gateway.
package proxy

import gateway "alloy/internal/http/gateway"

type Gateway = gateway.Gateway

func New(config Config) (*Gateway, error) {
	return gateway.New(gateway.Config{
		BaseURL: config.BaseURL, Auth: config.Auth,
		Request: config.Request, ObserveResponse: config.ObserveResponse,
		Timeout: config.Timeout, MaxRequestBytes: config.MaxRequestBytes,
	})
}
