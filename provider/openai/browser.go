package openai

// Browser declares managed, identity-pinned ChatGPT authorization. Unlike the
// legacy zero-option Provider, it uses the server's isolated profile storage
// and never falls back to an API key or environment credentials.
type Browser struct{}

func (Browser) AuthMethod() string { return "openai" }
