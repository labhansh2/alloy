package http

import (
	"errors"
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

	if err := authenticate(r); err != nil {
		return err
	}

	if !SameDestination(r, before) {
		return ErrUnavailable
	}

	return nil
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
