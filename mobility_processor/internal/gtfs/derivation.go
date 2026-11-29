package gtfs

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"mobility_processor/internal/gtfs/parser"
)

type segmentIdentity struct {
	Line  int64 `json:"operational_line_id"`
	CL    int64 `json:"operational_cl"`
	SL    int   `json:"operational_sl"`
	Start int   `json:"source_start_sequence"`
	End   int   `json:"source_end_sequence"`
	First int   `json:"geometry_start_anchor"`
	Last  int   `json:"geometry_end_anchor"`
}
type derivedTrip struct {
	segmentIdentity
	Trip        string  `json:"derived_trip_id"`
	Shape       string  `json:"derived_shape_id"`
	Code        string  `json:"derived_pattern_code"`
	Index       int     `json:"segment_index"`
	Parent      int64   `json:"parent_pattern_id"`
	SourceTrip  string  `json:"source_trip_id"`
	SourceShape string  `json:"source_shape_id"`
	Fingerprint string  `json:"source_pattern_fingerprint"`
	Origin      string  `json:"origin_stop_id"`
	Destination string  `json:"destination_stop_id"`
	Sequences   []int   `json:"original_sequences_in_local_order"`
	Evidence    string  `json:"evidence_reference"`
	Length      float64 `json:"length_m"`
}
type DerivationManifest struct {
	Configuration struct {
		Experimental bool   `json:"experimental"`
		Feed         int64  `json:"source_feed_version_id"`
		SHA          string `json:"source_checksum_sha256"`
		Rules        []struct {
			Parent   int64             `json:"parent_pattern_id"`
			Shape    string            `json:"source_shape_id"`
			Trip     string            `json:"source_trip_id"`
			Route    string            `json:"source_route_id"`
			Evidence string            `json:"evidence_reference"`
			Segments []segmentIdentity `json:"segments"`
		} `json:"rules"`
	} `json:"configuration"`
	Output  string        `json:"output_checksum_sha256"`
	Method  string        `json:"transformation_method"`
	Derived []derivedTrip `json:"derived_patterns"`
	payload []byte
}

func LoadDerivations(path string) (*DerivationManifest, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var m DerivationManifest
	if err = json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	m.payload = b
	return &m, m.validate()
}
func validSHA(s string) bool { b, e := hex.DecodeString(s); return e == nil && len(b) == sha256.Size }
func (m *DerivationManifest) validate() error {
	c := m.Configuration
	if !c.Experimental || c.Feed <= 0 || !validSHA(c.SHA) || !validSHA(m.Output) || m.Output == c.SHA || len(m.Derived) == 0 || m.Method != "experimental_ordered_vertex_partition_v1" {
		return fmt.Errorf("invalid experimental derivation manifest")
	}
	expected := map[string]segmentIdentity{}
	representative := map[string]string{}
	evidence := map[int64]string{}
	shapes := map[int64]string{}
	for _, r := range c.Rules {
		if r.Parent <= 0 || r.Trip == "" || r.Route == "" || r.Shape == "" || r.Evidence == "" || len(r.Segments) < 2 || shapes[r.Parent] != "" {
			return fmt.Errorf("invalid source rule")
		}
		shapes[r.Parent] = r.Shape
		evidence[r.Parent] = r.Evidence
		for i, s := range r.Segments {
			if s.Line <= 0 || s.CL <= 0 || s.SL <= 0 || s.Start < 0 || s.End <= s.Start || s.First < 0 || s.Last <= s.First || (i > 0 && (r.Segments[i-1].End != s.Start || r.Segments[i-1].Last != s.First)) {
				return fmt.Errorf("invalid configured partition")
			}
			code := fmt.Sprintf("%d.%d", r.Parent, i+1)
			expected[code] = s
			representative[code] = r.Trip
		}
	}
	seen := map[string]bool{}
	for _, d := range m.Derived {
		s, ok := expected[d.Code]
		shape := fmt.Sprintf("ope39-%d-%s-%s", c.Feed, c.SHA, d.Code)
		if !ok || s != d.segmentIdentity || d.Code != fmt.Sprintf("%d.%d", d.Parent, d.Index) || d.Shape != shape || d.Trip != shape+":"+d.SourceTrip || d.SourceTrip == "" || seen[d.Trip] || d.SourceShape != shapes[d.Parent] || d.Evidence != evidence[d.Parent] || !validSHA(d.Fingerprint) || d.Length <= 0 || len(d.Sequences) < 2 || d.Sequences[0] != s.Start || d.Sequences[len(d.Sequences)-1] != s.End {
			return fmt.Errorf("invalid manifest entry %q", d.Trip)
		}
		for i := 1; i < len(d.Sequences); i++ {
			if d.Sequences[i] <= d.Sequences[i-1] {
				return fmt.Errorf("unordered source occurrences")
			}
		}
		seen[d.Trip] = true
		if representative[d.Code] == d.SourceTrip {
			delete(representative, d.Code)
		}
	}
	if len(representative) > 0 {
		return fmt.Errorf("missing configured segments")
	}
	return nil
}
func (m *DerivationManifest) ValidateOutput(ctx context.Context, p *parser.PreparedFeed) error {
	if p.Checksum != m.Output {
		return fmt.Errorf("derived GTFS checksum mismatch")
	}
	expected := map[string]derivedTrip{}
	routes := map[int64]string{}
	for _, r := range m.Configuration.Rules {
		routes[r.Parent] = r.Route
	}
	for _, d := range m.Derived {
		t, ok := p.Index.Trips[d.Trip]
		if !ok || t.ShapeID != d.Shape || t.GTFSRouteID != routes[d.Parent] {
			return fmt.Errorf("derived trip/route/shape mismatch: %s", d.Trip)
		}
		expected[d.Trip] = d
	}
	prefix := fmt.Sprintf("ope39-%d-%s-", m.Configuration.Feed, m.Configuration.SHA)
	for id, t := range p.Index.Trips {
		if _, ok := expected[id]; !ok && strings.HasPrefix(t.ShapeID, prefix) {
			return fmt.Errorf("unlisted derived trip %s", id)
		}
	}
	return p.Groups(ctx, "stop_times.txt", func(g *parser.Dataset) error {
		ss := g.StopTimes
		d, ok := expected[ss[0].GTFSTripID]
		if !ok {
			return nil
		}
		if len(ss) != len(d.Sequences) || ss[0].GTFSStopID != d.Origin || ss[len(ss)-1].GTFSStopID != d.Destination {
			return fmt.Errorf("occurrence mismatch for %s", d.Trip)
		}
		for i, s := range ss {
			if s.StopSequence != i+1 {
				return fmt.Errorf("invalid local sequence")
			}
		}
		return nil
	})
}

func (m *DerivationManifest) source(ctx context.Context, db *sql.DB) (string, string, error) {
	var provider, name string
	err := db.QueryRowContext(ctx, `SELECT s.provider,s.name FROM ingest.feed_sources s JOIN ingest.feed_versions v ON v.feed_source_id=s.id
 JOIN ingest.feed_publications pub ON pub.feed_source_id=s.id AND pub.active_feed_version_id=v.id
 WHERE v.id=$1 AND v.checksum_sha256=$2 AND v.state='ready' AND s.source_kind='gtfs_schedule'`, m.Configuration.Feed, m.Configuration.SHA).Scan(&provider, &name)
	return provider, name, err
}

func (m *DerivationManifest) persist(ctx context.Context, tx *sql.Tx, feed int64) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO ingest.derivation_manifests(feed_version_id,source_feed_version_id,manifest) VALUES($1,$2,$3::jsonb)`, feed, m.Configuration.Feed, string(m.payload))
	if err != nil {
		return err
	}
	logical := map[string]int64{}
	for _, d := range m.Derived {
		var pattern, route int64
		var stopIDs, sourceIDs string
		err = tx.QueryRowContext(ctx, `SELECT p.id,p.route_id,
   (SELECT jsonb_agg(st.gtfs_stop_id ORDER BY ps.pattern_sequence)::text FROM gtfs.journey_pattern_stops ps
    JOIN gtfs.stops st ON(st.feed_version_id,st.id)=(ps.feed_version_id,ps.gtfs_stop_pk)
    WHERE (ps.feed_version_id,ps.pattern_id)=(p.feed_version_id,p.id)),
   (SELECT jsonb_agg(st.gtfs_stop_id ORDER BY ps.pattern_sequence)::text FROM gtfs.journey_pattern_stops ps
    JOIN gtfs.stops st ON(st.feed_version_id,st.id)=(ps.feed_version_id,ps.gtfs_stop_pk)
    WHERE (ps.feed_version_id,ps.pattern_id)=(parent.feed_version_id,parent.id) AND ps.pattern_sequence BETWEEN $11 AND $12
    HAVING jsonb_agg(ps.pattern_sequence ORDER BY ps.pattern_sequence)=$13::jsonb)
   FROM gtfs.trips t JOIN gtfs.journey_patterns p ON(p.feed_version_id,p.id)=(t.feed_version_id,t.pattern_id)
   JOIN gtfs.routes r ON(r.feed_version_id,r.id)=(p.feed_version_id,p.route_id)
   JOIN gtfs.shapes s ON(s.feed_version_id,s.id)=(p.feed_version_id,p.shape_id)
   JOIN gtfs.trips original ON original.feed_version_id=$4 AND original.gtfs_trip_id=$5
   JOIN gtfs.journey_patterns parent ON(parent.feed_version_id,parent.id)=(original.feed_version_id,original.pattern_id)
   JOIN gtfs.routes sr ON(sr.feed_version_id,sr.id)=(parent.feed_version_id,parent.route_id) AND sr.gtfs_route_id=r.gtfs_route_id
   JOIN gtfs.shapes sh ON(sh.feed_version_id,sh.id)=(parent.feed_version_id,parent.shape_id)
   JOIN ingest.derivation_line_identities l ON l.id=$8 AND l.sptrans_line_id=$9 AND l.sptrans_direction=$10 AND l.display_code=r.short_name AND l.provider='sptrans'
   WHERE t.feed_version_id=$1 AND t.gtfs_trip_id=$2 AND s.gtfs_shape_id=$3 AND s.geometry_status='valid'
   AND parent.id=$6 AND parent.fingerprint_sha256=$7 AND sh.gtfs_shape_id=$14
   AND p.gtfs_direction_id IS NOT DISTINCT FROM parent.gtfs_direction_id
   AND public.ST_AsBinary(s.path_geom) = (SELECT public.ST_AsBinary(public.ST_MakeLine(
      public.ST_SetSRID(public.ST_MakePoint(sp.longitude::float8,sp.latitude::float8),4326)
      ORDER BY sp.shape_point_sequence)) FROM gtfs.shape_points sp
      WHERE (sp.feed_version_id,sp.shape_id)=(parent.feed_version_id,sh.id)
      AND sp.shape_point_sequence BETWEEN $15 AND $16
      HAVING min(sp.shape_point_sequence)=$15 AND max(sp.shape_point_sequence)=$16)
   AND abs(public.ST_Length(s.path_geom::public.geography,false)-$17::float8) <= greatest(0.1,$17::float8*0.00001)`,
			feed, d.Trip, d.Shape, m.Configuration.Feed, d.SourceTrip, d.Parent, d.Fingerprint, d.Line, d.CL, d.SL, d.Start, d.End, raw(d.Sequences), d.SourceShape, d.First, d.Last, d.Length).Scan(&pattern, &route, &stopIDs, &sourceIDs)
		if err != nil {
			return fmt.Errorf("resolve %s: %w", d.Trip, err)
		}
		if stopIDs != sourceIDs {
			return fmt.Errorf("source stop identities differ for %s", d.Trip)
		}
		if id, ok := logical[d.Code]; ok {
			if id != pattern {
				return fmt.Errorf("multiple patterns for %s", d.Code)
			}
			continue
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO gtfs.pattern_derivations(feed_version_id,source_feed_version_id,derived_pattern_code,parent_pattern_id,pattern_id,route_id,line_id,operational_cl,operational_sl,length_m) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, feed, m.Configuration.Feed, d.Code, d.Parent, pattern, route, d.Line, d.CL, d.SL, d.Length)
		if err != nil {
			return err
		}
		logical[d.Code] = pattern
	}
	return nil
}
