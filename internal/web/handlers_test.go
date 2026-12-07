package web_test

import (
	"bytes"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/sgaunet/gpx-stats/internal/config"
	"github.com/sgaunet/gpx-stats/internal/web"
)

func testServer(t *testing.T, mutate func(c *config.Config)) *web.Server {
	t.Helper()
	cfg := config.Default()
	if mutate != nil {
		mutate(&cfg)
	}
	srv, err := web.NewServer(cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return srv
}

func fixtureBytes(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "testdata", name))
	if err != nil {
		t.Fatalf("reading fixture %s: %v", name, err)
	}
	return b
}

func getRequest(t *testing.T, target string) *http.Request {
	t.Helper()
	return httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
}

func uploadRequest(t *testing.T, content []byte, fields map[string]string) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("file", "activity.gpx")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(content); err != nil {
		t.Fatal(err)
	}
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/analyze", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return req
}

func serve(t *testing.T, srv *web.Server, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	return rec
}

func TestIndexShowsFormAndPrivacy(t *testing.T) {
	rec := serve(t, testServer(t, nil), getRequest(t, "/"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "not stored") {
		t.Errorf("index should state the file is not stored")
	}
	if !strings.Contains(body, `action="/analyze"`) {
		t.Errorf("index should contain the upload form")
	}
}

func TestAnalyzeValid(t *testing.T) {
	rec := serve(t, testServer(t, nil), uploadRequest(t, fixtureBytes(t, "sample.gpx"), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Activity statistics") {
		t.Errorf("expected results page")
	}
	if !strings.Contains(body, "<svg") {
		t.Errorf("expected an inline SVG chart in the results")
	}
}

// TestAnalyzeShowsEffort pins the canonical headings and legend strings from
// contracts/ui-labels.md on the results page. sample.gpx climbs 25 m over
// 0.16 km; the default 18 m dead-band counts 18 of them, so the climb figure
// reads 0.34 and, with no descent, both conventions agree.
func TestAnalyzeShowsEffort(t *testing.T) {
	rec := serve(t, testServer(t, nil), uploadRequest(t, fixtureBytes(t, "sample.gpx"), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()

	for _, want := range []string{
		"Descending elevation",
		"Effort km (climb)",
		"Effort km (climb + descent)",
		"0.34",
		"100 m ascent = 1 km",
		"100 m ascent = 1 km, 300 m descent = 1 km",
		// sample.gpx is timestamped, so all four rates are available.
		"Effort km/h (climb)",
		"Moving effort km/h (climb)",
		"Effort km/h (climb + descent)",
		"Moving effort km/h (climb + descent)",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("results page missing %q", want)
		}
	}
	if strings.Contains(body, "n/a") {
		t.Errorf("no metric should be unavailable for a timestamped track with elevation")
	}
}

// TestAnalyzeEffortRatesNeedTimes: the rates need timestamps as well as
// elevation, so a track carrying only elevation shows n/a for them while its
// effort totals still read as real figures.
func TestAnalyzeEffortRatesNeedTimes(t *testing.T) {
	rec := serve(t, testServer(t, nil), uploadRequest(t, fixtureBytes(t, "no_time.gpx"), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()

	for _, want := range []string{
		"Effort km (climb)",
		"Effort km/h (climb)",
		"Moving effort km/h (climb + descent)",
		"n/a",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("results page missing %q", want)
		}
	}
	// A rendered rate is a figure followed by its unit and then markup
	// ("3.01 km/h</dd>"); a label never is ("Effort km/h (climb)").
	if strings.Contains(body, "km/h<") {
		t.Errorf("no rate value should be rendered without timestamps")
	}
}

// FR-010: a track without elevation shows n/a, never a fabricated 0.00.
func TestAnalyzeEffortUnavailable(t *testing.T) {
	rec := serve(t, testServer(t, nil), uploadRequest(t, fixtureBytes(t, "no_ele.gpx"), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()

	if !strings.Contains(body, "Effort km (climb)") {
		t.Errorf("effort tiles should still be rendered")
	}
	if !strings.Contains(body, "n/a") {
		t.Errorf("expected n/a for the unavailable elevation metrics")
	}
	if strings.Contains(body, "0.00") {
		t.Errorf("must not render a zero effort figure when elevation is absent")
	}
}

func TestAnalyzeInvalidFile(t *testing.T) {
	rec := serve(t, testServer(t, nil), uploadRequest(t, []byte("this is not gpx"), nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Could not") {
		t.Errorf("expected an actionable error message")
	}
}

// TestAnalyzeMalicious is the security case: an XXE / entity-expansion GPX must
// be rejected with 400 and no crash, file read, or leak.
func TestAnalyzeMalicious(t *testing.T) {
	rec := serve(t, testServer(t, nil), uploadRequest(t, fixtureBytes(t, "malicious.gpx"), nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "root:") {
		t.Fatalf("response appears to contain local file contents (XXE leak)")
	}
}

func TestAnalyzeTooLarge(t *testing.T) {
	srv := testServer(t, func(c *config.Config) { c.MaxUploadBytes = 10 })
	rec := serve(t, srv, uploadRequest(t, fixtureBytes(t, "sample.gpx"), nil))
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", rec.Code)
	}
}

func TestAnalyzeMissingFileField(t *testing.T) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if err := mw.WriteField("pause_speed", "1.0"); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/analyze", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := serve(t, testServer(t, nil), req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestAnalyzeInvalidPauseField(t *testing.T) {
	req := uploadRequest(t, fixtureBytes(t, "sample.gpx"), map[string]string{"pause_duration": "notaduration"})
	rec := serve(t, testServer(t, nil), req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

// TestAnalyzeElevationNoiseOverride checks the threshold is overridable per
// upload: a threshold larger than any rise filters all gain away, so the
// elevation-derived figures read 0 instead of the default 18 m.
func TestAnalyzeElevationNoiseOverride(t *testing.T) {
	req := uploadRequest(t, fixtureBytes(t, "sample.gpx"), map[string]string{"elevation_noise": "1000"})
	rec := serve(t, testServer(t, nil), req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	for _, label := range []string{"Ascending elevation", "Descending elevation"} {
		if got := figure(t, rec.Body.String(), label); got != "0 m" {
			t.Errorf("%s = %q; a 1000 m threshold should filter it all away", label, got)
		}
	}
}

func TestAnalyzeInvalidElevationNoise(t *testing.T) {
	req := uploadRequest(t, fixtureBytes(t, "sample.gpx"), map[string]string{"elevation_noise": "notanumber"})
	rec := serve(t, testServer(t, nil), req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Elevation noise must be a number") {
		t.Errorf("expected an actionable error message, got: %s", rec.Body.String())
	}
}

// A negative threshold is caught by config validation, not by parsing.
func TestAnalyzeNegativeElevationNoise(t *testing.T) {
	req := uploadRequest(t, fixtureBytes(t, "sample.gpx"), map[string]string{"elevation_noise": "-1"})
	rec := serve(t, testServer(t, nil), req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Invalid settings") {
		t.Errorf("expected a validation error, got: %s", rec.Body.String())
	}
}

func TestAnalyzeRejectsGET(t *testing.T) {
	rec := serve(t, testServer(t, nil), getRequest(t, "/analyze"))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want 405", rec.Code)
	}
}

func TestStaticAssetServed(t *testing.T) {
	rec := serve(t, testServer(t, nil), getRequest(t, "/static/app.css"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "css") {
		t.Errorf("content-type = %q, want css", ct)
	}
}

// figure returns the rendered value of the legend entry labelled label, with
// markup stripped and whitespace collapsed ("1678 m"). It fails the test when
// the page has no such entry.
func figure(t *testing.T, body, label string) string {
	t.Helper()
	re := regexp.MustCompile(`(?s)<dt>(?:<svg.*?</svg>)?` + regexp.QuoteMeta(label) + `</dt>\s*<dd class="fig">(.*?)</dd>`)
	m := re.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("page has no figure labelled %q", label)
	}
	text := regexp.MustCompile(`<[^>]*>`).ReplaceAllString(m[1], "")
	return strings.Join(strings.Fields(text), " ")
}

// TestAnalyzeFigures pins the legend's headline figures for sample.gpx, read as
// a visitor reads them: value and unit together.
func TestAnalyzeFigures(t *testing.T) {
	body := serve(t, testServer(t, nil), uploadRequest(t, fixtureBytes(t, "sample.gpx"), nil)).Body.String()
	for label, want := range map[string]string{
		"Ascending elevation": "18 m",
		"Effort km (climb)":   "0.34",
	} {
		if got := figure(t, body, label); got != want {
			t.Errorf("%s = %q, want %q", label, got, want)
		}
	}
}
