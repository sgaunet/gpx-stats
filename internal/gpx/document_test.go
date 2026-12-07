package gpx_test

import (
	"bytes"
	"math"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/sgaunet/gpx-stats/internal/gpx"
)

// anyEle matches a whole <ele> element, with or without a namespace prefix.
var anyEle = regexp.MustCompile(`<([A-Za-z_][\w.-]*:)?ele>[^<]*</([A-Za-z_][\w.-]*:)?ele>`)

func parseDoc(t *testing.T, data []byte) *gpx.Document {
	t.Helper()
	doc, err := gpx.ParseDocument(bytes.NewReader(data), bigLimit, manyPoints)
	if err != nil {
		t.Fatalf("ParseDocument: %v", err)
	}
	return doc
}

func withElevations(t *testing.T, doc *gpx.Document, values map[int]float64) []byte {
	t.Helper()
	out, err := doc.WithElevations(values)
	if err != nil {
		t.Fatalf("WithElevations: %v", err)
	}
	return out
}

func reparse(t *testing.T, data []byte) gpx.Track {
	t.Helper()
	track, err := gpx.Parse(bytes.NewReader(data), bigLimit, manyPoints)
	if err != nil {
		t.Fatalf("output does not parse: %v\n%s", err, data)
	}
	return track
}

// TestDocumentAgreesWithParseOnEveryFixture pins the two guarantees every
// caller relies on: ParseDocument accepts and rejects exactly what Parse does,
// and with nothing to change the output is the input, byte for byte.
func TestDocumentAgreesWithParseOnEveryFixture(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("..", "..", "testdata", "*.gpx"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no fixtures found: %v", err)
	}
	for _, p := range paths {
		name := filepath.Base(p)
		t.Run(name, func(t *testing.T) {
			data := fixture(t, name)
			track, perr := gpx.Parse(bytes.NewReader(data), bigLimit, manyPoints)
			doc, derr := gpx.ParseDocument(bytes.NewReader(data), bigLimit, manyPoints)
			if (perr == nil) != (derr == nil) {
				t.Fatalf("Parse error %v, ParseDocument error %v: they must agree", perr, derr)
			}
			if perr != nil {
				if perr.Error() != derr.Error() {
					t.Errorf("errors differ: Parse %q, ParseDocument %q", perr, derr)
				}
				return
			}
			if len(doc.Track.Points) != len(track.Points) || doc.Track.HasElevation != track.HasElevation {
				t.Fatalf("Document.Track differs from Parse")
			}
			if out := withElevations(t, doc, nil); !bytes.Equal(out, data) {
				t.Errorf("no edits must reproduce the input byte for byte")
			}

			// Writing every point lands each value on the right point, and moves
			// nothing else.
			values := map[int]float64{}
			for i := range track.Points {
				values[i] = float64(i) + 0.25
			}
			got := reparse(t, withElevations(t, doc, values))
			if !got.HasElevation && len(got.Points) >= 2 {
				t.Errorf("every point filled, yet HasElevation is false")
			}
			for i, p := range got.Points {
				want := track.Points[i]
				if !p.HasEle || p.Ele != values[i] {
					t.Errorf("point %d: ele %v (has %v), want %v", i, p.Ele, p.HasEle, values[i])
				}
				if p.Lat != want.Lat || p.Lon != want.Lon || p.SegmentIndex != want.SegmentIndex ||
					p.HasTime != want.HasTime || !p.Time.Equal(want.Time) {
					t.Errorf("point %d changed beyond its elevation: %+v, want %+v", i, p, want)
				}
			}
		})
	}
}

func TestDocumentInsertsElevationAsFirstChild(t *testing.T) {
	data := fixture(t, "no_ele.gpx")
	doc := parseDoc(t, data)
	out := string(withElevations(t, doc, map[int]float64{0: 812, 2: 1520.5}))

	want := `<trkpt lat="45.0000" lon="6.0000"><ele>812</ele><time>`
	if !strings.Contains(out, want) {
		t.Errorf("output lacks %s:\n%s", want, out)
	}
	if !strings.Contains(out, `<trkpt lat="45.0000" lon="6.0008"><ele>1520.5</ele><time>`) {
		t.Errorf("third point not filled:\n%s", out)
	}
	// Only the two points asked for gained an element.
	if n := strings.Count(out, "<ele>"); n != 2 {
		t.Errorf("found %d <ele>, want 2", n)
	}
	if anyEle.ReplaceAllString(out, "") != string(data) {
		t.Errorf("removing the inserted elements must give back the input")
	}
	if track := reparse(t, []byte(out)); track.HasElevation {
		t.Errorf("two of four points filled: HasElevation must stay false")
	}
}

func TestDocumentEdits(t *testing.T) {
	tests := []struct {
		name   string
		in     string
		values map[int]float64
		want   string
	}{
		{
			name:   "self-closing point is opened",
			in:     `<gpx><trk><trkseg><trkpt lat="1" lon="2"/><trkpt lat="1" lon="3" /></trkseg></trk></gpx>`,
			values: map[int]float64{0: 10, 1: 11},
			want:   `<gpx><trk><trkseg><trkpt lat="1" lon="2"><ele>10</ele></trkpt><trkpt lat="1" lon="3" ><ele>11</ele></trkpt></trkseg></trk></gpx>`,
		},
		{
			name: "namespace prefix is reused",
			in: `<g:gpx xmlns:g="http://www.topografix.com/GPX/1/1"><g:trk><g:trkseg>` +
				`<g:trkpt lat="1" lon="2"><g:time>2023-06-15T08:00:00Z</g:time></g:trkpt>` +
				`<g:trkpt lat="1" lon="3"/></g:trkseg></g:trk></g:gpx>`,
			values: map[int]float64{0: 10, 1: 11},
			want: `<g:gpx xmlns:g="http://www.topografix.com/GPX/1/1"><g:trk><g:trkseg>` +
				`<g:trkpt lat="1" lon="2"><g:ele>10</g:ele><g:time>2023-06-15T08:00:00Z</g:time></g:trkpt>` +
				`<g:trkpt lat="1" lon="3"><g:ele>11</g:ele></g:trkpt></g:trkseg></g:trk></g:gpx>`,
		},
		{
			name:   "existing elevation is replaced in place",
			in:     `<gpx><trk><trkseg><trkpt lat="1" lon="2"> <ele> 99.0 </ele> </trkpt></trkseg></trk></gpx>`,
			values: map[int]float64{0: 1234.5678},
			want:   `<gpx><trk><trkseg><trkpt lat="1" lon="2"> <ele>1234.5678</ele> </trkpt></trkseg></trk></gpx>`,
		},
		{
			name:   "existing elevation not listed is kept",
			in:     `<gpx><trk><trkseg><trkpt lat="1" lon="2"><ele>99.0</ele></trkpt><trkpt lat="1" lon="3"></trkpt></trkseg></trk></gpx>`,
			values: map[int]float64{1: 7},
			want:   `<gpx><trk><trkseg><trkpt lat="1" lon="2"><ele>99.0</ele></trkpt><trkpt lat="1" lon="3"><ele>7</ele></trkpt></trkseg></trk></gpx>`,
		},
		{
			name: "everything else survives byte for byte",
			in: "<?xml version=\"1.0\"?>\r\n<!-- exported -->\r\n<gpx xmlns=\"http://www.topografix.com/GPX/1/1\">\r\n" +
				"<wpt lat=\"5\" lon=\"6\"><name><![CDATA[Col & <pass>]]></name></wpt>\r\n" +
				"<trk><name>Day &amp; night</name><trkseg>\r\n" +
				"<trkpt lat='1' lon='2'><!-- note --><extensions><x:trkpt xmlns:x=\"urn:x\" lat=\"0\" lon=\"0\"/></extensions></trkpt>\r\n" +
				"</trkseg></trk></gpx>\r\n",
			values: map[int]float64{0: -3.5},
			want: "<?xml version=\"1.0\"?>\r\n<!-- exported -->\r\n<gpx xmlns=\"http://www.topografix.com/GPX/1/1\">\r\n" +
				"<wpt lat=\"5\" lon=\"6\"><name><![CDATA[Col & <pass>]]></name></wpt>\r\n" +
				"<trk><name>Day &amp; night</name><trkseg>\r\n" +
				"<trkpt lat='1' lon='2'><ele>-3.5</ele><!-- note --><extensions><x:trkpt xmlns:x=\"urn:x\" lat=\"0\" lon=\"0\"/></extensions></trkpt>\r\n" +
				"</trkseg></trk></gpx>\r\n",
		},
		{
			name:   "plain decimal, never an exponent",
			in:     `<gpx><trk><trkseg><trkpt lat="1" lon="2"></trkpt><trkpt lat="1" lon="3"></trkpt></trkseg></trk></gpx>`,
			values: map[int]float64{0: 1e-7, 1: 8848.86},
			want:   `<gpx><trk><trkseg><trkpt lat="1" lon="2"><ele>0.0000001</ele></trkpt><trkpt lat="1" lon="3"><ele>8848.86</ele></trkpt></trkseg></trk></gpx>`,
		},
		{
			name: "points across segments and tracks keep their order",
			in: `<gpx><trk><trkseg><trkpt lat="1" lon="1"/></trkseg><trkseg><trkpt lat="1" lon="2"/></trkseg></trk>` +
				`<trk><trkseg><trkpt lat="1" lon="3"/></trkseg></trk></gpx>`,
			values: map[int]float64{0: 1, 1: 2, 2: 3},
			want: `<gpx><trk><trkseg><trkpt lat="1" lon="1"><ele>1</ele></trkpt></trkseg><trkseg><trkpt lat="1" lon="2"><ele>2</ele></trkpt></trkseg></trk>` +
				`<trk><trkseg><trkpt lat="1" lon="3"><ele>3</ele></trkpt></trkseg></trk></gpx>`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := parseDoc(t, []byte(tt.in))
			if got := string(withElevations(t, doc, tt.values)); got != tt.want {
				t.Errorf("got\n%s\nwant\n%s", got, tt.want)
			}
			if got := string(withElevations(t, doc, nil)); got != tt.in {
				t.Errorf("the Document must not change between calls")
			}
		})
	}
}

// TestDocumentRestoresStrippedHRPStage is issue #22's acceptance in miniature:
// a planner export with no <ele> at all gains one on every point, and a diff
// against the input shows nothing but the added elements.
func TestDocumentRestoresStrippedHRPStage(t *testing.T) {
	original := fixture(t, "hrp_j01.gpx")
	ref := reparse(t, original)
	stripped := anyEle.ReplaceAll(original, nil)

	doc := parseDoc(t, stripped)
	if doc.Track.HasElevation {
		t.Fatal("stripped fixture still has elevation")
	}
	values := make(map[int]float64, len(ref.Points))
	for i, p := range ref.Points {
		values[i] = p.Ele
	}
	out := withElevations(t, doc, values)

	if !bytes.Equal(anyEle.ReplaceAll(out, nil), stripped) {
		t.Fatal("the output differs from the input by more than the inserted <ele> elements")
	}
	got := reparse(t, out)
	if !got.HasElevation {
		t.Fatal("every point filled, yet HasElevation is false")
	}
	for i, p := range got.Points {
		if p.Ele != ref.Points[i].Ele {
			t.Fatalf("point %d: ele %v, want %v", i, p.Ele, ref.Points[i].Ele)
		}
	}
}

func TestParseDocumentErrors(t *testing.T) {
	tests := []struct {
		name, in, want string
		maxPoints      int
	}{
		{
			name: "duplicate elevation",
			in:   `<gpx><trk><trkseg><trkpt lat="1" lon="2"><ele>1</ele><ele>2</ele></trkpt></trkseg></trk></gpx>`,
			want: "track point 1 has more than one <ele>",
		},
		{
			name:      "point limit, same as Parse",
			in:        `<gpx><trk><trkseg><trkpt lat="1" lon="2"/><trkpt lat="1" lon="3"/></trkseg></trk></gpx>`,
			want:      "maximum of 1 track points",
			maxPoints: 1,
		},
		{
			name: "not gpx, same as Parse",
			in:   `<kml></kml>`,
			want: "missing <gpx> root element",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			limit := manyPoints
			if tt.maxPoints > 0 {
				limit = tt.maxPoints
			}
			_, err := gpx.ParseDocument(strings.NewReader(tt.in), bigLimit, limit)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to mention %q", err, tt.want)
			}
		})
	}

	if _, err := gpx.ParseDocument(strings.NewReader("<gpx></gpx>"), 4, manyPoints); err == nil ||
		!strings.Contains(err.Error(), "maximum size of 4 bytes") {
		t.Errorf("size limit: error = %v", err)
	}
}

func TestWithElevationsRejectsBadValues(t *testing.T) {
	doc := parseDoc(t, fixture(t, "no_ele.gpx"))
	for name, values := range map[string]map[int]float64{
		"index past the end": {4: 1},
		"negative index":     {-1: 1},
		"NaN":                {0: math.NaN()},
		"infinity":           {0: math.Inf(1)},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := doc.WithElevations(values); err == nil {
				t.Fatal("expected an error")
			}
		})
	}
}

// TestParseDocumentMirrorsParseOnHiddenPoints covers <trkpt> elements Parse
// never sees as points, because it decodes their parent whole. The locator must
// skip them too, or every edit after one would land on the wrong point.
func TestParseDocumentMirrorsParseOnHiddenPoints(t *testing.T) {
	for name, in := range map[string]string{
		"inside trk name":      `<gpx><trk><name>x<trkpt lat="1" lon="1"/></name><trkseg><trkpt lat="1" lon="2"/></trkseg></trk></gpx>`,
		"inside metadata time": `<gpx><metadata><time>x<trkpt lat="1" lon="1"/></time></metadata><trk><trkseg><trkpt lat="1" lon="2"/></trkseg></trk></gpx>`,
		"inside another point": `<gpx><trk><trkseg><trkpt lat="1" lon="2"><extensions><trkpt lat="1" lon="1"/></extensions></trkpt></trkseg></trk></gpx>`,
	} {
		t.Run(name, func(t *testing.T) {
			doc := parseDoc(t, []byte(in))
			if len(doc.Track.Points) != 1 {
				t.Fatalf("got %d points, want 1", len(doc.Track.Points))
			}
			out := string(withElevations(t, doc, map[int]float64{0: 5}))
			if !strings.Contains(out, `<trkpt lat="1" lon="2"><ele>5</ele>`) {
				t.Errorf("the elevation did not land on the real point:\n%s", out)
			}
		})
	}
}
