package gpx

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
)

// Document is a GPX file held as its raw bytes, together with the parsed Track
// and the byte position of every track point.
//
// It exists to edit a file without re-encoding it. encoding/xml does not
// round-trip namespaces cleanly, and Track keeps only what the statistics need,
// so waypoints, names and extensions would be lost. A Document splices new
// content in by byte offset instead. Everything it does not touch is copied
// verbatim.
type Document struct {
	// Track is exactly what Parse returns for the same bytes. Track.Points[i]
	// and the i-th <trkpt> of the document are the same point.
	Track Track

	data  []byte
	sites []site
}

// site locates one <trkpt> in Document.data.
type site struct {
	// tagEnd is the offset just past the start tag: past ">" for an ordinary
	// tag, past "/>" for a self-closing one.
	tagEnd      int
	selfClosing bool
	// name is the element name exactly as written, namespace prefix included
	// (e.g. "trkpt" or "gpx:trkpt").
	name string
	// hasEle records a direct child <ele>; eleStart and eleEnd delimit its
	// content, between the start and end tags.
	hasEle   bool
	eleStart int
	eleEnd   int
}

// ParseDocument reads a GPX document from r, parses it exactly as Parse does
// (same validation, same limits, same errors) and records where each track
// point sits in the raw bytes.
func ParseDocument(r io.Reader, maxBytes int64, maxPoints int) (*Document, error) {
	data, err := readLimited(r, maxBytes)
	if err != nil {
		return nil, err
	}
	track, err := parseData(data, maxPoints)
	if err != nil {
		return nil, err
	}
	sites, err := locate(data)
	if err != nil {
		return nil, err
	}
	// Both passes must agree on which elements are track points; if they ever
	// disagree, an edit would land on the wrong point.
	if len(sites) != len(track.Points) {
		return nil, fmt.Errorf("unsupported gpx structure: found %d <trkpt> elements but parsed %d track points",
			len(sites), len(track.Points))
	}
	return &Document{Track: track, data: data, sites: sites}, nil
}

// locate walks the document's tokens and records the position of each <trkpt>
// that parseData turns into a track point. It mirrors parseData: a trkpt
// matches by local name at any depth, a trkpt nested inside another one is not
// a point (parseData decodes the outer one whole), and the elements parseData
// consumes as strings are skipped whole here too.
func locate(data []byte) ([]site, error) {
	dec := newDecoder(data)
	var sites []site
	var path []string
	cur := -1       // index in sites of the open <trkpt>, -1 outside one
	pointDepth := 0 // len(path) at that <trkpt>'s start tag
	inEle := false

	for {
		// InputOffset is the end of the last token and the start of the next,
		// so these two bracket the token Token returns.
		before := int(dec.InputOffset())
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("parsing gpx: %w", err)
		}
		after := int(dec.InputOffset())

		switch t := tok.(type) {
		case xml.StartElement:
			path = append(path, t.Name.Local)
			switch {
			case cur >= 0:
				if len(path) == pointDepth+1 && t.Name.Local == "ele" {
					s := &sites[cur]
					if s.hasEle {
						return nil, fmt.Errorf("track point %d has more than one <ele>; keep one and retry", cur+1)
					}
					s.hasEle, s.eleStart = true, after
					inEle = true
				}
			case t.Name.Local == "trkpt":
				tag := data[before:after]
				name, err := rawName(tag)
				if err != nil {
					return nil, err
				}
				sites = append(sites, site{
					tagEnd:      after,
					selfClosing: bytes.HasSuffix(tag, []byte("/>")),
					name:        name,
				})
				cur, pointDepth = len(sites)-1, len(path)
			case (t.Name.Local == "name" || t.Name.Local == "type") && parentIs(path, "trk"),
				t.Name.Local == "time" && parentIs(path, "metadata"):
				// parseData decodes these whole as strings, so nothing inside
				// them is ever a track point.
				if err := dec.Skip(); err != nil {
					return nil, fmt.Errorf("parsing gpx: %w", err)
				}
				path = path[:len(path)-1]
			}
		case xml.EndElement:
			if cur >= 0 {
				if inEle && len(path) == pointDepth+1 {
					sites[cur].eleEnd = before
					inEle = false
				}
				if len(path) == pointDepth {
					cur = -1
				}
			}
			if len(path) > 0 {
				path = path[:len(path)-1]
			}
		}
	}
	return sites, nil
}

// rawName returns an element's name as written in its start tag, namespace
// prefix included.
func rawName(tag []byte) (string, error) {
	if len(tag) < 2 || tag[0] != '<' {
		return "", errors.New("unsupported gpx structure: cannot locate a <trkpt> start tag")
	}
	end := bytes.IndexAny(tag[1:], " \t\r\n/>")
	if end <= 0 {
		return "", errors.New("unsupported gpx structure: cannot read a <trkpt> start tag")
	}
	return string(tag[1 : 1+end]), nil
}

// WithElevations returns a copy of the document in which each track point
// listed in values (keyed by index in Track.Points) carries that elevation, in
// meters.
//
// A point that already has an <ele> keeps the element and gets its content
// replaced. A point without one gets a new <ele> as its first child, as GPX 1.1
// requires, under the point's own namespace prefix. A self-closing <trkpt/> is
// opened to make room for it. Every byte not covered by those edits is copied
// unchanged, and the Document itself is never modified.
//
// Values are written as given, unrounded, in plain decimal notation (never an
// exponent, which xsd:decimal does not allow).
func (d *Document) WithElevations(values map[int]float64) ([]byte, error) {
	type edit struct {
		start, end int
		text       string
	}
	edits := make([]edit, 0, len(values))
	for i, v := range values {
		if i < 0 || i >= len(d.sites) {
			return nil, fmt.Errorf("no track point %d (the document has %d)", i, len(d.sites))
		}
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, fmt.Errorf("elevation %g for track point %d is not a finite number", v, i+1)
		}
		s := d.sites[i]
		num := strconv.FormatFloat(v, 'f', -1, 64)
		ele := s.elementName("ele")
		element := "<" + ele + ">" + num + "</" + ele + ">"
		switch {
		case s.hasEle:
			edits = append(edits, edit{s.eleStart, s.eleEnd, num})
		case s.selfClosing:
			edits = append(edits, edit{s.tagEnd - len("/>"), s.tagEnd, ">" + element + "</" + s.name + ">"})
		default:
			edits = append(edits, edit{s.tagEnd, s.tagEnd, element})
		}
	}
	slices.SortFunc(edits, func(a, b edit) int { return a.start - b.start })

	var b bytes.Buffer
	b.Grow(len(d.data) + 32*len(edits))
	pos := 0
	for _, e := range edits {
		b.Write(d.data[pos:e.start])
		b.WriteString(e.text)
		pos = e.end
	}
	b.Write(d.data[pos:])
	return b.Bytes(), nil
}

// elementName returns local under the same namespace prefix as the track point,
// so a new child lands in the GPX namespace whether the document binds it as
// the default namespace or to a prefix.
func (s site) elementName(local string) string {
	if i := strings.IndexByte(s.name, ':'); i >= 0 {
		return s.name[:i+1] + local
	}
	return local
}
