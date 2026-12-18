package http

import (
	"errors"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

type RequestPolicy struct {
	SetHeaders   map[string]string `json:"set_headers,omitempty"`
	StripHeaders []string          `json:"strip_headers,omitempty"`
	StripQuery   []string          `json:"strip_query,omitempty"`
}

// CompilePolicy validates against the resolved credential application and owns
// its data. It is pure, shared by declaration validation and registration.
func CompilePolicy(policy RequestPolicy, credentialHeader string) (RequestPolicy, error) {
	next := RequestPolicy{SetHeaders: make(map[string]string), StripHeaders: slices.Clone(policy.StripHeaders), StripQuery: slices.Clone(policy.StripQuery)}
	for name, value := range policy.SetHeaders {
		canonical := http.CanonicalHeaderKey(name)
		if validateHeaderName(name) != nil || forbiddenStaticHeader(name) || strings.EqualFold(name, credentialHeader) {
			return RequestPolicy{}, errors.New("request policy cannot set an invalid or authority-related header")
		}

		for _, c := range value {
			if c != '\t' && (c < 32 || c == 127) {
				return RequestPolicy{}, errors.New("invalid static header value")
			}
		}

		if _, exists := next.SetHeaders[canonical]; exists {
			return RequestPolicy{}, errors.New("duplicate case-insensitive static header")
		}

		next.SetHeaders[canonical] = value
	}

	for i, name := range next.StripHeaders {
		if validateHeaderName(name) != nil {
			return RequestPolicy{}, errors.New("invalid stripped header name")
		}

		next.StripHeaders[i] = http.CanonicalHeaderKey(name)
	}

	for _, name := range next.StripQuery {
		if name == "" || strings.ContainsAny(name, "\r\n\x00&=#%? \t") {
			return RequestPolicy{}, errors.New("invalid stripped query name")
		}
	}

	return next, nil
}

func forbiddenStaticHeader(name string) bool {
	switch http.CanonicalHeaderKey(name) {
	case "Authorization", "X-Api-Key", "Api-Key", "X-Goog-Api-Key", "X-Goog-User-Project":
		return true
	}

	return reservedCredentialHeader(name)
}

// PrepareRequest applies HTTP/provider policy to the routed request, then
// allows authentication to sign the query without changing the destination.
func PrepareRequest(r *http.Request, policy RequestPolicy, authenticate func(*http.Request) error) error {
	before := *r.URL
	StripCallerAuthority(r.Header)

	if err := policy.Apply(r); err != nil {
		return ErrUnavailable
	}

	// Only the authentication view can reopen the upload. Leaving GetBody
	// on the transport request could make a signed operation replayable.
	// Exclude inbound fields such as RequestURI and parsed forms: they
	// can still contain caller data removed by routing and policy.
	view := (&http.Request{
		Method: r.Method, URL: r.URL, Host: r.Host, Header: r.Header,
		ContentLength: r.ContentLength, GetBody: r.GetBody,
	}).WithContext(r.Context())

	r.GetBody = nil
	if view.GetBody == nil {
		if r.Body != nil && r.Body != http.NoBody {
			return ErrUnavailable
		}

		view.GetBody = func() (io.ReadCloser, error) { return http.NoBody, nil }
	}

	body, err := view.GetBody()
	if err != nil {
		return ErrUnavailable
	}
	defer body.Close()

	view.Body = body
	if err := authenticate(view); err != nil {
		return err
	}

	if !SameDestination(view, before) || view.Method != r.Method || view.ContentLength != r.ContentLength ||
		len(view.TransferEncoding) != 0 || len(view.Trailer) != 0 || view.Header.Get("Trailer") != "" {
		return ErrUnavailable
	}

	// Preserve request-scoped evidence and native negotiation state, but
	// never forward the driver's reader or a replacement body factory.
	*r = *r.WithContext(view.Context())
	r.Header, r.URL, r.Host = view.Header, view.URL, view.Host

	return r.Context().Err()
}

// Apply runs after caller authority stripping and before credential injection.
func (p RequestPolicy) Apply(r *http.Request) error {
	if len(p.StripQuery) > 0 {
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			return errors.New("malformed upstream query")
		}

		for _, name := range p.StripQuery {
			query.Del(name)
		}

		r.URL.RawQuery = query.Encode()
	}

	for _, name := range p.StripHeaders {
		r.Header.Del(name)
	}

	for name, value := range p.SetHeaders {
		r.Header.Set(name, value)
	}

	return nil
}

// MergePolicy preserves required preset sanitization and fixed header values.
func MergePolicy(required, configured RequestPolicy) (RequestPolicy, error) {
	left, err := CompilePolicy(required, "")
	if err != nil {
		return RequestPolicy{}, err
	}

	right, err := CompilePolicy(configured, "")
	if err != nil {
		return RequestPolicy{}, err
	}

	for name, value := range right.SetHeaders {
		if fixed, ok := left.SetHeaders[name]; ok && fixed != value {
			return RequestPolicy{}, errors.New("request policy conflicts with required header")
		}
	}

	maps.Copy(left.SetHeaders, right.SetHeaders)
	left.StripHeaders = append(left.StripHeaders, right.StripHeaders...)
	left.StripQuery = append(left.StripQuery, right.StripQuery...)

	return left, nil
}
