package proxy

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestUpstreamTrailersAreNotForwarded(t *testing.T) {
	g := gateway(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Trailer", "Set-Cookie, X-Secret")
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: native\n\n")
		w.(http.Flusher).Flush()
		w.Header().Set("Set-Cookie", "secret=upstream")
		w.Header().Set("X-Secret", "upstream-secret")
	}, nil)

	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { g.ServeHTTP(w, r, Owner{Key: "alice"}) }))
	defer local.Close()

	response, err := http.Get(local.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()

	body, err := io.ReadAll(response.Body)
	if err != nil || string(body) != "data: native\n\n" {
		t.Fatalf("body: %q, %v", body, err)
	}

	if len(response.Trailer) != 0 || response.Header.Get("Set-Cookie") != "" || response.Header.Get("X-Secret") != "" {
		t.Fatal("upstream trailers leaked")
	}
}
