// Package openaicompat configures Alloy connections for OpenAI-compatible APIs.
package openaicompat

import (
	"net/http"

	native "github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
)

func Client(baseURL string, client *http.Client) native.Client {
	return native.NewClient(
		option.WithBaseURL(baseURL),
		option.WithAPIKey("alloy-gateway"),
		option.WithHTTPClient(client),
		option.WithMaxRetries(0),
		option.WithOrganization(""),
		option.WithProject(""),
	)
}
