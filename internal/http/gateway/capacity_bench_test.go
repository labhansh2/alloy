package gateway

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sync"
	"testing"
	"time"
)

// Run with -benchtime=1x. Each writer holds its first SSE chunk until every
// request has either reached the downstream or been rejected.
type heldWriter struct {
	*httptest.ResponseRecorder
	start   time.Time
	arrived chan<- arrival
	release <-chan struct{}
}

type arrival struct {
	status  int
	latency time.Duration
}

func (w *heldWriter) Write(p []byte) (int, error) {
	if w.Body.Len() == 0 {
		w.arrived <- arrival{w.Code, time.Since(w.start)}

		if w.Code == 200 {
			<-w.release
		}
	}

	return w.ResponseRecorder.Write(p)
}

func BenchmarkConcurrentUploads(b *testing.B) {
	const count = 64

	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)

		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: ready\n\n")
		w.(http.Flusher).Flush()
	}))
	defer up.Close()

	g, err := New(Config{BaseURL: up.URL, Auth: func(*http.Request) error { return nil }})
	if err != nil {
		b.Fatal(err)
	}
	defer g.Close()

	payload := make([]byte, 1<<20)

	for b.Loop() {
		var before, held runtime.MemStats

		runtime.GC()
		runtime.ReadMemStats(&before)

		arrived := make(chan arrival, count)
		release := make(chan struct{})

		var wg sync.WaitGroup
		for range count {
			wg.Go(func() {
				r := httptest.NewRequest("POST", "/", bytes.NewReader(payload))
				w := &heldWriter{httptest.NewRecorder(), time.Now(), arrived, release}
				g.ServeHTTP(w, r)
			})
		}

		var (
			accepted, rejected int
			first, busy        time.Duration
		)

		for range count {
			a := <-arrived
			switch a.status {
			case 200:
				accepted++
				first += a.latency
			case 503:
				rejected++
				busy += a.latency
			default:
				b.Errorf("unexpected status %d", a.status)
			}
		}

		runtime.GC()
		runtime.ReadMemStats(&held)
		close(release)
		wg.Wait()
		b.ReportMetric(float64(accepted), "streams")
		b.ReportMetric(float64(rejected), "busy")
		b.ReportMetric(float64(int64(held.HeapAlloc)-int64(before.HeapAlloc))/(1<<20), "MiB-live")
		b.ReportMetric(float64(first.Microseconds())/float64(accepted), "us/first")

		if rejected > 0 {
			b.ReportMetric(float64(busy.Nanoseconds())/float64(rejected)/1000, "us/busy")
		}
	}
}
