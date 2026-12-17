package openai

import (
	"alloy/internal/provider/presets"
	"alloy/service"
)

// SIWCDriver is the declarative OAuth policy name used for Sign in with
// ChatGPT plan usage.
const SIWCDriver = presets.OpenAISIWCDriver

// SIWCAuth returns the OpenAI Sign in with ChatGPT OAuth declaration.
func SIWCAuth() service.OAuth {
	config := presets.OpenAISIWCAuth()

	return service.OAuth{
		Source:           service.Managed(),
		Issuer:           config.Issuer,
		AuthorizationURL: config.AuthorizationURL,
		TokenURL:         config.TokenURL,
		ClientID:         config.ClientID,
		RedirectURL:      config.RedirectURL,
		Scopes:           config.Scopes,
		Resource:         config.Resource,
		Policy:           config.Policy,
	}
}

// WithSIWC selects Sign in with ChatGPT plan usage using shared OAuth policy.
func WithSIWC() Option { return WithAuth(SIWCAuth()) }
