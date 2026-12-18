package gateway

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCapacityBeforeUploadAndAuthentication(t *testing.T) {
	var auth, calls atomic.Int32

	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1) }))
	defer up.Close()

	g, err := New(Config{BaseURL: up.URL, MaxConcurrentRequests: 1, Auth: func(*http.Request) error { auth.Add(1); return nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()

	local := httptest.NewServer(g)
	defer local.Close()

	reader, writer := io.Pipe()
	done := make(chan int, 1)

	go func() {
		w := httptest.NewRecorder()
		g.ServeHTTP(w, httptest.NewRequest("POST", "/", reader))

		done <- w.Code
	}()

	defer writer.Close()
	// The synchronous pipe write completes only once the gateway reads.
	if _, err := writer.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}

	conn, err := net.Dial("tcp", local.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	// Withhold the rest of this upload until the rejection arrives.
	_, _ = io.WriteString(conn, "POST / HTTP/1.1\r\nHost: localhost\r\nContent-Length: 10\r\n\r\nx")

	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}

	res.Body.Close()

	if res.StatusCode != 503 || auth.Load() != 0 || calls.Load() != 0 {
		t.Fatal("saturated request reached authentication or upstream")
	}

	_ = writer.CloseWithError(io.ErrUnexpectedEOF)

	if code := <-done; code != 413 {
		t.Fatalf("interrupted upload: %d", code)
	}

	w := httptest.NewRecorder()
	g.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))

	if w.Code != 200 || calls.Load() != 1 {
		t.Fatal("upload slot not recovered")
	}
}

func TestCapacityRecoveredAfterFailures(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/partial" {
			w.Header().Set("Content-Length", "100")
			_, _ = io.WriteString(w, "partial")
		}
	}))
	defer up.Close()

	g, err := New(Config{BaseURL: up.URL, MaxConcurrentRequests: 1, Auth: func(r *http.Request) error {
		if r.URL.Path == "/fail" {
			return errors.New("failed")
		}

		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()

	for _, tc := range []struct {
		path string
		want int
	}{{"fail", 502}, {"partial", 200}, {"ok", 200}} {
		r := httptest.NewRequest("GET", "/", nil)
		r.SetPathValue("path", tc.path)

		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)

		if w.Code != tc.want || tc.path == "partial" && w.Body.String() != "partial" {
			t.Fatalf("%s: %d %q", tc.path, w.Code, w.Body.String())
		}
	}
}

func TestDefaultCapacityAndStreamCancellation(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: ready\n\n")
	}))
	defer up.Close()

	g, err := New(Config{BaseURL: up.URL, Auth: func(*http.Request) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()

	if cap(g.slots) != 32 {
		t.Fatal("wrong HTTP default")
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	arrived := make(chan arrival, 32)

	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			w := &heldWriter{httptest.NewRecorder(), time.Now(), arrived, ctx.Done()}
			g.ServeHTTP(w, httptest.NewRequestWithContext(ctx, "GET", "/", nil))
		})
	}

	for range 32 {
		if a := <-arrived; a.status != 200 {
			t.Fatalf("stream status %d", a.status)
		}
	}

	w := httptest.NewRecorder()
	g.ServeHTTP(w, httptest.NewRequest("POST", "/", strings.NewReader("excess")))

	if w.Code != 503 {
		t.Fatalf("overflow status %d", w.Code)
	}

	cancel()
	wg.Wait()

	if len(g.slots) != 0 {
		t.Fatal("canceled streams retained slots")
	}
}
