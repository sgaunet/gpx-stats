package dem_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sgaunet/gpx-stats/internal/config"
	"github.com/sgaunet/gpx-stats/internal/dem"
)

// fakeDEM is an in-memory Open Topo Data server. It answers every location
// with lat*1000 meters, unless fail says otherwise for that call number
// (counting from 1).
type fakeDEM struct {
	mu     sync.Mutex
	bodies []string
	fail   func(call int, w http.ResponseWriter, r *http.Request) bool
}

func (f *fakeDEM) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.bodies = append(f.bodies, string(raw))
	call := len(f.bodies)
	f.mu.Unlock()

	if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
		http.Error(w, `{"status":"INVALID_REQUEST","error":"want a JSON POST"}`, http.StatusBadRequest)
		return
	}
	if f.fail != nil && f.fail(call, w, r) {
		return
	}
	var req struct {
		Locations string `json:"locations"`
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		http.Error(w, `{"status":"INVALID_REQUEST","error":"bad json"}`, http.StatusBadRequest)
		return
	}
	type result struct {
		Elevation *float64 `json:"elevation"`
	}
	var results []result
	for pair := range strings.SplitSeq(req.Locations, "|") {
		lat, _ := strconv.ParseFloat(strings.SplitN(pair, ",", 2)[0], 64)
		v := lat * 1000
		results = append(results, result{&v})
	}
	if err := json.NewEncoder(w).Encode(struct {
		Status  string   `json:"status"`
		Results []result `json:"results"`
	}{"OK", results}); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func (f *fakeDEM) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.bodies)
}

func newFake(t *testing.T, f *fakeDEM) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return srv
}

// fastConfig points at url with no pacing and no backoff, so the tests run in
// milliseconds.
func fastConfig(url string) config.DEM {
	c := config.DefaultDEM()
	c.URL = url
	c.Interval = 0
	c.Backoff = 0
	c.Timeout = 2 * time.Second
	return c
}

func locations(n int) []dem.Location {
	locs := make([]dem.Location, n)
	for i := range locs {
		locs[i] = dem.Location{Lat: float64(i) / 1000, Lon: 6.5}
	}
	return locs
}

func TestLookupBatchesInOrder(t *testing.T) {
	f := &fakeDEM{}
	srv := newFake(t, f)
	var progress []string
	got, err := dem.New(fastConfig(srv.URL)).Lookup(context.Background(), locations(250),
		func(done, total int) { progress = append(progress, fmt.Sprintf("%d/%d", done, total)) })
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if len(got) != 250 {
		t.Fatalf("got %d elevations, want 250", len(got))
	}
	for i, e := range got {
		if !e.OK || e.Meters != float64(i) {
			t.Fatalf("elevation[%d] = %+v, want {%d true}", i, e, i)
		}
	}
	if f.calls() != 3 {
		t.Fatalf("calls = %d, want 3 (100+100+50)", f.calls())
	}
	for i, want := range []int{100, 100, 50} {
		var req struct{ Locations string }
		if err := json.Unmarshal([]byte(f.bodies[i]), &req); err != nil {
			t.Fatalf("body %d: %v", i, err)
		}
		if n := len(strings.Split(req.Locations, "|")); n != want {
			t.Errorf("batch %d has %d locations, want %d", i, n, want)
		}
	}
	if want := `{"locations":"0,6.5|0.001,6.5|`; !strings.HasPrefix(f.bodies[0], want) {
		t.Errorf("body = %.60s…, want prefix %s", f.bodies[0], want)
	}
	if strings.Join(progress, " ") != "1/3 2/3 3/3" {
		t.Errorf("progress = %v, want [1/3 2/3 3/3]", progress)
	}
}

func TestLookupNullIsNotOK(t *testing.T) {
	srv := newFake(t, &fakeDEM{fail: func(_ int, w http.ResponseWriter, _ *http.Request) bool {
		_, _ = io.WriteString(w, `{"status":"OK","results":[{"elevation":12.5},{"elevation":null}]}`)
		return true
	}})
	got, err := dem.New(fastConfig(srv.URL)).Lookup(context.Background(), locations(2), nil)
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if !got[0].OK || got[0].Meters != 12.5 {
		t.Errorf("first = %+v, want {12.5 true}", got[0])
	}
	if got[1].OK {
		t.Errorf("second = %+v, want OK=false for a null elevation", got[1])
	}
}

func TestLookupRetriesTransientFailures(t *testing.T) {
	for _, code := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable, http.StatusInternalServerError} {
		t.Run(strconv.Itoa(code), func(t *testing.T) {
			f := &fakeDEM{fail: func(call int, w http.ResponseWriter, _ *http.Request) bool {
				if call < 3 {
					w.WriteHeader(code)
					return true
				}
				return false
			}}
			srv := newFake(t, f)
			got, err := dem.New(fastConfig(srv.URL)).Lookup(context.Background(), locations(3), nil)
			if err != nil {
				t.Fatalf("Lookup: %v", err)
			}
			if len(got) != 3 || f.calls() != 3 {
				t.Fatalf("got %d elevations after %d calls, want 3 after 3", len(got), f.calls())
			}
		})
	}
}

func TestLookupGivesUpAfterMaxAttempts(t *testing.T) {
	f := &fakeDEM{fail: func(_ int, w http.ResponseWriter, _ *http.Request) bool {
		w.WriteHeader(http.StatusBadGateway)
		return true
	}}
	srv := newFake(t, f)
	cfg := fastConfig(srv.URL)
	cfg.MaxAttempts = 3
	_, err := dem.New(cfg).Lookup(context.Background(), locations(1), nil)
	if err == nil {
		t.Fatal("expected an error")
	}
	if f.calls() != 3 {
		t.Errorf("calls = %d, want 3", f.calls())
	}
	for _, want := range []string{"DEM request 1/1", "giving up after 3 attempts", "502"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

func TestLookupRetriesTimeouts(t *testing.T) {
	f := &fakeDEM{fail: func(call int, _ http.ResponseWriter, r *http.Request) bool {
		if call == 1 {
			<-r.Context().Done() // hang until the client gives up
			return true
		}
		return false
	}}
	srv := newFake(t, f)
	cfg := fastConfig(srv.URL)
	cfg.Timeout = 100 * time.Millisecond
	got, err := dem.New(cfg).Lookup(context.Background(), locations(2), nil)
	if err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	if len(got) != 2 || f.calls() != 2 {
		t.Fatalf("got %d elevations after %d calls, want 2 after 2", len(got), f.calls())
	}
}

func TestLookupDoesNotRetryClientErrors(t *testing.T) {
	f := &fakeDEM{fail: func(_ int, w http.ResponseWriter, _ *http.Request) bool {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"status":"INVALID_REQUEST","error":"Unknown dataset 'nope'.\u001b[31m"}`)
		return true
	}}
	srv := newFake(t, f)
	_, err := dem.New(fastConfig(srv.URL)).Lookup(context.Background(), locations(1), nil)
	if err == nil {
		t.Fatal("expected an error")
	}
	if f.calls() != 1 {
		t.Errorf("calls = %d, want 1 (a 400 is not transient)", f.calls())
	}
	for _, want := range []string{"400", "Unknown dataset 'nope'.", "--dem-url"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
	if strings.ContainsRune(err.Error(), '\x1b') {
		t.Errorf("error %q carries an escape sequence from the server", err)
	}
}

func TestLookupRejectsBadResponses(t *testing.T) {
	tests := []struct {
		name, body, want string
	}{
		{"not json", `<html>hello</html>`, "not valid JSON"},
		{"status not OK", `{"status":"SERVER_ERROR","error":"boom"}`, "boom"},
		{"too few results", `{"status":"OK","results":[{"elevation":1}]}`, "1 results for 2 locations"},
		{"too high", `{"status":"OK","results":[{"elevation":1},{"elevation":12000}]}`, "implausible"},
		{"too low", `{"status":"OK","results":[{"elevation":1},{"elevation":-20000}]}`, "implausible"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeDEM{fail: func(_ int, w http.ResponseWriter, _ *http.Request) bool {
				_, _ = io.WriteString(w, tt.body)
				return true
			}}
			srv := newFake(t, f)
			_, err := dem.New(fastConfig(srv.URL)).Lookup(context.Background(), locations(2), nil)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to mention %q", err, tt.want)
			}
			if f.calls() != 1 {
				t.Errorf("calls = %d, want 1 (a malformed answer is not retried)", f.calls())
			}
		})
	}
}

func TestLookupPacesRequests(t *testing.T) {
	f := &fakeDEM{}
	srv := newFake(t, f)
	cfg := fastConfig(srv.URL)
	cfg.BatchSize = 1
	cfg.Interval = 40 * time.Millisecond
	start := time.Now()
	if _, err := dem.New(cfg).Lookup(context.Background(), locations(3), nil); err != nil {
		t.Fatalf("Lookup: %v", err)
	}
	// Three requests means two waits. Only the lower bound is asserted: a
	// loaded CI machine may be slower, never faster.
	if elapsed := time.Since(start); elapsed < 80*time.Millisecond {
		t.Errorf("3 requests took %s, want at least 80ms at a 40ms interval", elapsed)
	}
}

func TestLookupStopsOnCancel(t *testing.T) {
	f := &fakeDEM{}
	srv := newFake(t, f)
	cfg := fastConfig(srv.URL)
	cfg.BatchSize = 1
	cfg.Interval = time.Hour // the second request would wait forever
	ctx, cancel := context.WithCancel(context.Background())
	_, err := dem.New(cfg).Lookup(ctx, locations(2), func(int, int) { cancel() })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if f.calls() != 1 {
		t.Errorf("calls = %d, want 1", f.calls())
	}
}

func TestLookupEmpty(t *testing.T) {
	f := &fakeDEM{}
	srv := newFake(t, f)
	got, err := dem.New(fastConfig(srv.URL)).Lookup(context.Background(), nil, nil)
	if err != nil || len(got) != 0 || f.calls() != 0 {
		t.Fatalf("Lookup(nil) = %v, %v after %d calls; want no elevations, no error, no call", got, err, f.calls())
	}
}
