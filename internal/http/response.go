package http

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptrace"
	"strings"

	"golang.org/x/net/http/httpguts"
)

// ResponseTransport protects the response metadata that ReverseProxy handles
// outside ModifyResponse. ForwardTrailers opts in to supported HTTP trailers.
type ResponseTransport struct {
	Base            http.RoundTripper
	ForwardTrailers bool
}

func (t ResponseTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	// ReverseProxy installs a trace that copies upstream 1xx headers directly
	// to the downstream writer. Inherit the other hooks on a fresh trace and
	// disable that callback before invoking the transport. Downstream 100
	// Continue is generated independently by net/http when reading the upload.
	trace := &httptrace.ClientTrace{}
	ctx := httptrace.WithClientTrace(r.Context(), trace)
	trace.Got1xxResponse = nil

	response, err := t.Base.RoundTrip(r.WithContext(ctx))
	if err != nil || response.StatusCode == http.StatusSwitchingProtocols {
		return response, err
	}

	body := &responseBody{
		ReadCloser:      response.Body,
		response:        response,
		forwardTrailers: t.ForwardTrailers,
		connection:      response.Header.Values("Connection"),
	}
	// Filter declarations before ReverseProxy sends headers, and recheck at
	// EOF/Close when the transport may populate even undeclared trailers.
	body.filterTrailers()
	response.Body = body

	return response, nil
}

// ValidateResponseStatus rejects redirects and protocol switches. Adapters may
// reject additional statuses after observing the upstream response.
func ValidateResponseStatus(status int) error {
	switch status {
	case http.StatusSwitchingProtocols:
		return errors.New("upstream HTTP upgrades are not supported")
	case http.StatusMultipleChoices, http.StatusMovedPermanently, http.StatusFound,
		http.StatusSeeOther, http.StatusUseProxy, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return errors.New("upstream HTTP redirects are not supported")
	default:
		return nil
	}
}

// StripResponseCredentials removes cookies and authentication challenges from
// metadata destined for the caller.
func StripResponseCredentials(header http.Header) {
	header.Del("Set-Cookie")
	header.Del("Set-Cookie2")
	header.Del("Www-Authenticate")
	header.Del("Proxy-Authenticate")
}

type responseBody struct {
	io.ReadCloser
	response        *http.Response
	forwardTrailers bool
	connection      []string
}

func (b *responseBody) filterTrailers() {
	if !b.forwardTrailers {
		b.response.Trailer = nil
		return
	}

	trailers := b.response.Trailer
	StripResponseCredentials(trailers)

	for _, line := range b.connection {
		for field := range strings.SplitSeq(line, ",") {
			trailers.Del(strings.TrimSpace(field))
		}
	}

	for field := range trailers {
		// Upgrade is hop-by-hop but is not covered by ValidTrailerHeader.
		if field == "Upgrade" || !httpguts.ValidTrailerHeader(field) {
			delete(trailers, field)
		}
	}
}

func (b *responseBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil {
		b.filterTrailers()
	}

	return n, err
}

func (b *responseBody) Close() error {
	err := b.ReadCloser.Close()
	b.filterTrailers()

	return err
}
