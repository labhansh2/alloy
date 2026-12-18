package proxy

import (
	"errors"
	"maps"
	"net/http"
	"slices"

	mcpheaders "alloy/internal/mcp"
)

type authTransport struct {
	base http.RoundTripper
	auth func(*http.Request) error
}

func (t authTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	endpoint, host, method := *r.URL, r.Host, r.Method
	length, encoding := r.ContentLength, slices.Clone(r.TransferEncoding)
	protected := protocolHeaders(r.Header).Clone()

	if err := t.auth(r); err != nil {
		return nil, errors.New("MCP upstream authentication unavailable")
	}

	if r.URL == nil || *r.URL != endpoint || r.Host != host {
		return nil, errors.New("MCP authentication changed upstream destination")
	}

	if r.Method != method || r.ContentLength != length || !slices.Equal(r.TransferEncoding, encoding) ||
		len(r.Trailer) != 0 || !maps.EqualFunc(protected, protocolHeaders(r.Header), slices.Equal) {
		return nil, errors.New("MCP authentication changed protected request metadata")
	}

	for name := range r.Header {
		if !mcpheaders.ProtocolHeader(name) && mcpheaders.ValidateCredentialHeader(name) != nil {
			return nil, errors.New("MCP authentication used a reserved header")
		}
	}

	return t.base.RoundTrip(r)
}

func protocolHeaders(header http.Header) http.Header {
	protected := make(http.Header)

	for name, values := range header {
		if mcpheaders.ProtocolHeader(name) {
			// Compare raw map keys so alternate casing cannot insert a
			// duplicate or hide a change from canonical Header accessors.
			protected[name] = values
		}
	}

	return protected
}
