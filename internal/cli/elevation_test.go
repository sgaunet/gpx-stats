package cli_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sgaunet/gpx-stats/internal/gpx"
)

// demServer is a fake Open Topo Data endpoint. It answers the n-th location of
// a request with 1000 + 50·n meters, or null when null(n) says so. Every test
// talks to one of these: no test reaches the real API.
type demServer struct {
	*httptest.Server

	calls atomic.Int32
}

func newDEMServer(t *testing.T, null func(n int) bool) *demServer {
	t.Helper()
	d := &demServer{}
	d.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.calls.Add(1)
		var req struct{ Locations string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, `{"status":"INVALID_REQUEST","error":"bad body"}`, http.StatusBadRequest)
			return
		}
		type result struct {
			Elevation *float64 `json:"elevation"`
		}
		var results []result
		for n := range strings.Split(req.Locations, "|") {
			v := 1000 + 50*float64(n)
			if null != nil && null(n) {
				results = append(results, result{})
				continue
			}
			results = append(results, result{&v})
		}
		_ = json.NewEncoder(w).Encode(struct {
			Status  string   `json:"status"`
			Results []result `json:"results"`
		}{"OK", results})
	}))
	t.Cleanup(d.Close)
	return d
}

func fixturePath(name string) string { return filepath.Join("..", "..", "testdata", name) }

// copyFixture puts a copy of a fixture in a temporary directory, so a test can
// check that the command never touched it.
func copyFixture(t *testing.T, name string) (string, []byte) {
	t.Helper()
	data, err := os.ReadFile(fixturePath(name))
	if err != nil {
		t.Fatal(err)
	}
	return writeTemp(t, name, data), data
}

func writeTemp(t *testing.T, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func parseGPX(t *testing.T, data []byte) gpx.Track {
	t.Helper()
	track, err := gpx.Parse(bytes.NewReader(data), 1<<20, 1000)
	if err != nil {
		t.Fatalf("output is not a valid GPX: %v\n%s", err, data)
	}
	return track
}

func TestElevationFillsToStdout(t *testing.T) {
	srv := newDEMServer(t, nil)
	in, original := copyFixture(t, "no_ele.gpx")

	code, out, errOut := run("elevation", "--dem-url", srv.URL, in)
	if code != 0 {
		t.Fatalf("exit = %d, want 0 (stderr: %s)", code, errOut)
	}
	track := parseGPX(t, []byte(out))
	if !track.HasElevation {
		t.Fatalf("output has no elevation:\n%s", out)
	}
	for i, p := range track.Points {
		if want := 1000 + 50*float64(i); p.Ele != want {
			t.Errorf("point %d: ele %v, want %v", i, p.Ele, want)
		}
	}
	if got := strings.Count(out, "<ele>"); got != 4 {
		t.Errorf("found %d <ele>, want 4", got)
	}
	for _, want := range []string{"querying 127.0.0.1", "4 track points in 1 requests", "filled 4 of 4 track points"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr lacks %q:\n%s", want, errOut)
		}
	}
	if strings.Contains(errOut, "warning") {
		t.Errorf("nothing was mixed, yet stderr warns:\n%s", errOut)
	}
	assertUnchanged(t, in, original)
}

func TestElevationWritesOutputFile(t *testing.T) {
	srv := newDEMServer(t, nil)
	in, original := copyFixture(t, "no_ele.gpx")
	outPath := filepath.Join(t.TempDir(), "filled.gpx")

	code, out, errOut := run("elevation", "--dem-url", srv.URL, "-o", outPath, in)
	if code != 0 {
		t.Fatalf("exit = %d, want 0 (stderr: %s)", code, errOut)
	}
	if out != "" {
		t.Errorf("with -o, stdout must stay empty, got:\n%s", out)
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if !parseGPX(t, data).HasElevation {
		t.Errorf("output file has no elevation")
	}
	assertUnchanged(t, in, original)

	// The point of the command: gpx-stats now reports what it could not.
	code, js, errOut := run("--json", outPath)
	if code != 0 {
		t.Fatalf("stats exit = %d (stderr: %s)", code, errOut)
	}
	var stats map[string]any
	if err := json.Unmarshal([]byte(js), &stats); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"ascendingElevationM", "descendingElevationM", "effortKmClimb"} {
		if stats[key] == nil {
			t.Errorf("%s is still null after filling", key)
		}
	}
	code, text, _ := run(outPath)
	if code != 0 || strings.Contains(text, "no elevation data") {
		t.Errorf("text report still says elevation is unavailable:\n%s", text)
	}
}

func TestElevationRefusesToOverwriteInput(t *testing.T) {
	srv := newDEMServer(t, nil)
	in, original := copyFixture(t, "no_ele.gpx")
	link := filepath.Join(t.TempDir(), "link.gpx")
	if err := os.Symlink(in, link); err != nil {
		t.Fatal(err)
	}
	for name, outPath := range map[string]string{"same path": in, "symlink to input": link} {
		t.Run(name, func(t *testing.T) {
			code, out, errOut := run("elevation", "--dem-url", srv.URL, "-o", outPath, in)
			if code != 2 {
				t.Fatalf("exit = %d, want 2", code)
			}
			if !strings.Contains(errOut, "refusing to write over the input") ||
				!strings.Contains(errOut, "use -w") || out != "" {
				t.Errorf("stdout %q, stderr %q", out, errOut)
			}
		})
	}
	if srv.calls.Load() != 0 {
		t.Errorf("DEM called %d times, want 0", srv.calls.Load())
	}
	assertUnchanged(t, in, original)
}

func TestElevationNothingToFillMakesNoCall(t *testing.T) {
	srv := newDEMServer(t, nil)
	tests := []struct{ fixture, note string }{
		{"sample.gpx", "already has an elevation"},
		{"single_point.gpx", "already has an elevation"},
	}
	for _, tt := range tests {
		t.Run(tt.fixture, func(t *testing.T) {
			in, original := copyFixture(t, tt.fixture)
			code, out, errOut := run("elevation", "--dem-url", srv.URL, in)
			if code != 0 {
				t.Fatalf("exit = %d, want 0 (stderr: %s)", code, errOut)
			}
			if out != string(original) {
				t.Errorf("stdout must be the input, unchanged")
			}
			if !strings.Contains(errOut, tt.note) {
				t.Errorf("stderr lacks %q:\n%s", tt.note, errOut)
			}
		})
	}

	empty := writeTemp(t, "empty.gpx", []byte(`<gpx><wpt lat="1" lon="2"/></gpx>`))
	code, out, errOut := run("elevation", "--dem-url", srv.URL, empty)
	if code != 0 || out != `<gpx><wpt lat="1" lon="2"/></gpx>` || !strings.Contains(errOut, "no track points") {
		t.Errorf("no points: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	if srv.calls.Load() != 0 {
		t.Errorf("DEM called %d times, want 0", srv.calls.Load())
	}
}

func TestElevationReportsCoverageGaps(t *testing.T) {
	srv := newDEMServer(t, func(n int) bool { return n == 1 || n == 2 })
	in, _ := copyFixture(t, "no_ele.gpx")

	code, out, errOut := run("elevation", "--dem-url", srv.URL, in)
	if code != 0 {
		t.Fatalf("exit = %d, want 0 (stderr: %s)", code, errOut)
	}
	if got := strings.Count(out, "<ele>"); got != 2 {
		t.Errorf("found %d <ele>, want 2 (the two null points get none)", got)
	}
	for _, want := range []string{
		"filled 2 of 4 track points",
		"no value for 2 track points",
		"2 track points still have no <ele>",
		"report elevation as unavailable",
	} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr lacks %q:\n%s", want, errOut)
		}
	}
}

// mixedGPX has a recorded elevation on its first point only.
const mixedGPX = `<?xml version="1.0" encoding="UTF-8"?>
<gpx version="1.1" creator="test" xmlns="http://www.topografix.com/GPX/1/1"><trk><trkseg>
<trkpt lat="45.0000" lon="6.0000"><ele>412.0</ele></trkpt>
<trkpt lat="45.0000" lon="6.0004"></trkpt>
<trkpt lat="45.0000" lon="6.0008"></trkpt>
</trkseg></trk></gpx>
`

func TestElevationWarnsAboutMixedSources(t *testing.T) {
	srv := newDEMServer(t, nil)
	in := writeTemp(t, "mixed.gpx", []byte(mixedGPX))

	code, out, errOut := run("elevation", "--dem-url", srv.URL, in)
	if code != 0 {
		t.Fatalf("exit = %d, want 0 (stderr: %s)", code, errOut)
	}
	track := parseGPX(t, []byte(out))
	if track.Points[0].Ele != 412 || track.Points[1].Ele != 1000 || track.Points[2].Ele != 1050 {
		t.Errorf("elevations = %v, %v, %v; want the recorded 412 kept and 1000, 1050 filled",
			track.Points[0].Ele, track.Points[1].Ele, track.Points[2].Ele)
	}
	for _, want := range []string{"filled 2 of 2", "1 track points keep their recorded elevation", "--replace"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr lacks %q:\n%s", want, errOut)
		}
	}

	code, out, errOut = run("elevation", "--replace", "--dem-url", srv.URL, in)
	if code != 0 {
		t.Fatalf("--replace exit = %d (stderr: %s)", code, errOut)
	}
	track = parseGPX(t, []byte(out))
	for i, p := range track.Points {
		if want := 1000 + 50*float64(i); p.Ele != want {
			t.Errorf("--replace point %d: ele %v, want %v", i, p.Ele, want)
		}
	}
	if !strings.Contains(errOut, "filled 3 of 3") || strings.Contains(errOut, "warning") {
		t.Errorf("--replace stderr:\n%s", errOut)
	}
	if strings.Count(out, "<ele>") != 3 {
		t.Errorf("--replace must reuse the existing <ele>, not add a second one:\n%s", out)
	}
}

func TestElevationDEMFailureWritesNothing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"status":"INVALID_REQUEST","error":"Unknown dataset."}`)
	}))
	t.Cleanup(srv.Close)
	in, original := copyFixture(t, "no_ele.gpx")
	outPath := filepath.Join(t.TempDir(), "filled.gpx")

	code, out, errOut := run("elevation", "--dem-url", srv.URL, "-o", outPath, in)
	if code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	if out != "" {
		t.Errorf("stdout must stay empty on failure, got:\n%s", out)
	}
	if _, err := os.Stat(outPath); !os.IsNotExist(err) {
		t.Errorf("-o file must not exist after a failure (stat: %v)", err)
	}
	for _, want := range []string{"Unknown dataset.", "--dem-url", "nothing was written"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr lacks %q:\n%s", want, errOut)
		}
	}
	assertUnchanged(t, in, original)
}

func TestElevationUsageErrors(t *testing.T) {
	in, _ := copyFixture(t, "no_ele.gpx")
	tests := []struct {
		name string
		args []string
		code int
		want string
	}{
		{"no path", []string{"elevation"}, 2, "usage: gpx-stats elevation"},
		{"two paths", []string{"elevation", in, in}, 2, "usage: gpx-stats elevation"},
		{"ftp url", []string{"elevation", "--dem-url", "ftp://example.com/v1/x", in}, 2, "invalid --dem-url"},
		{"relative url", []string{"elevation", "--dem-url", "v1/eudem25m", in}, 2, "invalid --dem-url"},
		{"bad max points", []string{"elevation", "--max-points", "0", in}, 2, "invalid configuration"},
		{"version is not a subcommand flag", []string{"elevation", "--version", in}, 2, ""},
		{"missing file", []string{"elevation", "--dem-url", "http://127.0.0.1:1", fixturePath("nope.gpx")}, 1, "cannot open"},
		{"malicious file", []string{"elevation", "--dem-url", "http://127.0.0.1:1", fixturePath("malicious.gpx")}, 1, "error:"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, out, errOut := run(tt.args...)
			if code != tt.code {
				t.Fatalf("exit = %d, want %d (stderr: %s)", code, tt.code, errOut)
			}
			if out != "" {
				t.Errorf("stdout must stay empty, got %q", out)
			}
			if !strings.Contains(errOut, tt.want) {
				t.Errorf("stderr lacks %q:\n%s", tt.want, errOut)
			}
		})
	}
}

func TestElevationHelpExitsZero(t *testing.T) {
	code, _, errOut := run("elevation", "-h")
	if code != 0 || !strings.Contains(errOut, "-dem-url") || !strings.Contains(errOut, "sent to the DEM server") {
		t.Errorf("exit %d, stderr:\n%s", code, errOut)
	}
}

func TestStatsUsageListsElevation(t *testing.T) {
	_, _, errOut := run()
	if !strings.Contains(errOut, "gpx-stats elevation [flags] <in.gpx>") {
		t.Errorf("usage does not list the elevation subcommand:\n%s", errOut)
	}
}

func assertUnchanged(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("input file %s was modified", path)
	}
}

// filledFrom reports whether data is original with <ele> elements added and
// nothing else changed.
func filledFrom(data, original []byte) bool {
	return bytes.Equal(regexp.MustCompile(`<ele>[^<]*</ele>`).ReplaceAll(data, nil), original)
}

// onlyFile asserts that dir holds exactly the named file: no temporary file
// was left behind.
func onlyFile(t *testing.T, dir, name string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if len(names) != 1 || names[0] != name {
		t.Errorf("directory holds %v, want only %s", names, name)
	}
}

func TestElevationInPlace(t *testing.T) {
	srv := newDEMServer(t, nil)
	in, original := copyFixture(t, "no_ele.gpx")
	if err := os.Chmod(in, 0o640); err != nil {
		t.Fatal(err)
	}

	code, out, errOut := run("elevation", "-w", "--dem-url", srv.URL, in)
	if code != 0 {
		t.Fatalf("exit = %d, want 0 (stderr: %s)", code, errOut)
	}
	if out != "" {
		t.Errorf("with -w, stdout must stay empty, got:\n%s", out)
	}
	if !strings.Contains(errOut, "updated "+in+" in place") {
		t.Errorf("stderr lacks the in-place confirmation:\n%s", errOut)
	}
	data, err := os.ReadFile(in)
	if err != nil {
		t.Fatal(err)
	}
	if !parseGPX(t, data).HasElevation {
		t.Errorf("the file has no elevation after -w")
	}
	if !filledFrom(data, original) {
		t.Errorf("the file changed by more than the inserted <ele> elements")
	}
	info, err := os.Stat(in)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o640 {
		t.Errorf("mode = %v, want 0640 kept", info.Mode().Perm())
	}
	onlyFile(t, filepath.Dir(in), filepath.Base(in))
}

func TestElevationInPlaceRejectsOutput(t *testing.T) {
	srv := newDEMServer(t, nil)
	in, original := copyFixture(t, "no_ele.gpx")
	other := filepath.Join(t.TempDir(), "other.gpx")

	code, out, errOut := run("elevation", "-w", "-o", other, "--dem-url", srv.URL, in)
	if code != 2 {
		t.Fatalf("exit = %d, want 2", code)
	}
	if out != "" || !strings.Contains(errOut, "mutually exclusive") {
		t.Errorf("stdout %q, stderr %q", out, errOut)
	}
	if srv.calls.Load() != 0 {
		t.Errorf("DEM called %d times, want 0", srv.calls.Load())
	}
	if _, err := os.Stat(other); !os.IsNotExist(err) {
		t.Errorf("-o file must not exist (stat: %v)", err)
	}
	assertUnchanged(t, in, original)
}

func TestElevationInPlaceNothingToFillLeavesFileAlone(t *testing.T) {
	srv := newDEMServer(t, nil)
	in, original := copyFixture(t, "sample.gpx")
	past := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(in, past, past); err != nil {
		t.Fatal(err)
	}

	code, out, errOut := run("elevation", "-w", "--dem-url", srv.URL, in)
	if code != 0 {
		t.Fatalf("exit = %d, want 0 (stderr: %s)", code, errOut)
	}
	if out != "" || !strings.Contains(errOut, "The file is left unchanged.") {
		t.Errorf("stdout %q, stderr %q", out, errOut)
	}
	if srv.calls.Load() != 0 {
		t.Errorf("DEM called %d times, want 0", srv.calls.Load())
	}
	assertUnchanged(t, in, original)
	info, err := os.Stat(in)
	if err != nil {
		t.Fatal(err)
	}
	if !info.ModTime().Equal(past) {
		t.Errorf("mtime = %v, want %v: a file with nothing to fill must not be rewritten", info.ModTime(), past)
	}
}

func TestElevationInPlaceDEMFailureLeavesFileAlone(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"status":"INVALID_REQUEST","error":"Unknown dataset."}`)
	}))
	t.Cleanup(srv.Close)
	in, original := copyFixture(t, "no_ele.gpx")

	code, out, errOut := run("elevation", "-w", "--dem-url", srv.URL, in)
	if code != 1 {
		t.Fatalf("exit = %d, want 1", code)
	}
	if out != "" || !strings.Contains(errOut, "nothing was written") {
		t.Errorf("stdout %q, stderr %q", out, errOut)
	}
	assertUnchanged(t, in, original)
	onlyFile(t, filepath.Dir(in), filepath.Base(in))
}

func TestElevationInPlaceThroughSymlink(t *testing.T) {
	srv := newDEMServer(t, nil)
	target, original := copyFixture(t, "no_ele.gpx")
	link := filepath.Join(t.TempDir(), "link.gpx")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	code, _, errOut := run("elevation", "-w", "--dem-url", srv.URL, link)
	if code != 0 {
		t.Fatalf("exit = %d, want 0 (stderr: %s)", code, errOut)
	}
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the link was replaced by a regular file (mode %v)", info.Mode())
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if !parseGPX(t, data).HasElevation || !filledFrom(data, original) {
		t.Errorf("the link's target was not filled in place")
	}
	onlyFile(t, filepath.Dir(target), filepath.Base(target))
}

func TestElevationInPlaceUnwritableDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	srv := newDEMServer(t, nil)
	in, original := copyFixture(t, "no_ele.gpx")
	dir := filepath.Dir(in)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	code, out, errOut := run("elevation", "-w", "--dem-url", srv.URL, in)
	if code != 1 {
		t.Fatalf("exit = %d, want 1 (stderr: %s)", code, errOut)
	}
	if out != "" || !strings.Contains(errOut, "the file is unchanged") {
		t.Errorf("stdout %q, stderr %q", out, errOut)
	}
	assertUnchanged(t, in, original)
	onlyFile(t, dir, filepath.Base(in))
}
