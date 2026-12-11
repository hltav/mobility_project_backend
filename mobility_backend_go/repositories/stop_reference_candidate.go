package repositories

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"math"

	"go.laravel.com/db"
)

//go:embed stop_reference_candidates.sql
var stopReferenceCandidatesSQL string

type StopReferenceCandidate struct{}

type CandidateReview struct {
	Status string `json:"status"`
	Reason string `json:"reason"`
}

type candidateEvidence struct {
	CanonicalStopID         *int64  `json:"canonical_stop_id"`
	ExistingCanonicalStopID *int64  `json:"existing_canonical_stop_id"`
	ExistingReferenceStatus *string `json:"existing_reference_status"`
	ExistingProviderMatches bool    `json:"existing_provider_matches"`
	LocationType            *int16  `json:"location_type"`
	LineCompatible          bool    `json:"line_compatible"`
	WithinRadius            bool    `json:"within_radius"`
	PatternMappingConfirmed bool    `json:"pattern_mapping_confirmed"`
	EligibleCount           int64   `json:"eligible_count"`
	OppositeDirectionServed bool    `json:"opposite_direction_served"`
}

type Candidate struct {
	FeedVersionID           int64           `json:"feed_version_id"`
	PatternID               int64           `json:"pattern_id"`
	RouteID                 int64           `json:"route_id"`
	GTFSDirectionID         *int16          `json:"gtfs_direction_id" db:"gtfs_direction_id"`
	LineID                  int64           `json:"line_id"`
	SPTransLineID           int64           `json:"sptrans_line_id" db:"sptrans_line_id"`
	SPTransDirection        int16           `json:"sptrans_direction" db:"sptrans_direction"`
	GTFSProvider            string          `json:"gtfs_provider" db:"gtfs_provider"`
	ChecksumSHA256          string          `json:"checksum_sha256"`
	GTFSStopPK              int64           `json:"gtfs_stop_pk" db:"gtfs_stop_pk"`
	ExternalStopID          string          `json:"external_stop_id"`
	StopCode                *string         `json:"stop_code"`
	GTFSStopName            *string         `json:"gtfs_stop_name" db:"gtfs_stop_name"`
	PatternSequence         int             `json:"pattern_sequence"`
	ParentGTFSStopPK        *int64          `json:"parent_gtfs_stop_pk" db:"parent_gtfs_stop_pk"`
	CanonicalStopID         *int64          `json:"canonical_stop_id"`
	SPTransStopCode         *int64          `json:"sptrans_stop_code" db:"sptrans_stop_code"`
	SPTransStopName         *string         `json:"sptrans_stop_name" db:"sptrans_stop_name"`
	SPTransReferenceID      *int64          `json:"sptrans_reference_id" db:"sptrans_reference_id"`
	SPTransReferenceMethod  *string         `json:"sptrans_reference_method" db:"sptrans_reference_method"`
	DistanceM               *float64        `json:"distance_m"`
	RadiusM                 float64         `json:"radius_m"`
	ExistingReferenceID     *int64          `json:"existing_reference_id"`
	ExistingReferenceStatus *string         `json:"existing_reference_status"`
	Evidence                json.RawMessage `json:"evidence"`
	Review                  CandidateReview `json:"review" db:"-"`
}

const DefaultStopReferenceRadiusM = 50

func (StopReferenceCandidate) Candidates(ctx context.Context, feedID, patternID, lineID int64, radiusM float64) ([]Candidate, error) {
	if feedID <= 0 || patternID <= 0 || lineID <= 0 || math.IsNaN(radiusM) || radiusM <= 0 || radiusM > 200 {
		return nil, errors.New("explicit feed, pattern, line and radius (0,200] metres required")
	}
	rows, err := db.From(ctx).Select[Candidate](ctx, stopReferenceCandidatesSQL, feedID, patternID, lineID, radiusM)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		var evidence candidateEvidence
		if err := json.Unmarshal(rows[i].Evidence, &evidence); err != nil {
			return nil, err
		}
		rows[i].Review = classifyCandidate(evidence)
	}
	return rows, nil
}

func classifyCandidate(e candidateEvidence) CandidateReview {
	if e.CanonicalStopID == nil {
		return CandidateReview{"unavailable", "no_confirmed_sptrans_candidate"}
	}
	same := e.ExistingCanonicalStopID != nil && *e.CanonicalStopID == *e.ExistingCanonicalStopID
	if e.ExistingReferenceStatus != nil && *e.ExistingReferenceStatus == "confirmed" {
		switch {
		case !e.ExistingProviderMatches:
			return CandidateReview{"ambiguous", "existing_reference_provider_requires_review"}
		case same:
			return CandidateReview{"confirmed", "existing_confirmed_source_reference"}
		default:
			return CandidateReview{"rejected", "conflicts_with_confirmed_reference"}
		}
	}
	switch {
	case e.ExistingReferenceStatus != nil && *e.ExistingReferenceStatus == "rejected" && same:
		return CandidateReview{"rejected", "existing_rejection"}
	case e.LocationType == nil || *e.LocationType != 0:
		return CandidateReview{"rejected", "not_a_boarding_stop"}
	case !e.LineCompatible:
		return CandidateReview{"rejected", "no_confirmed_membership_for_selected_cl"}
	case !e.WithinRadius:
		return CandidateReview{"rejected", "outside_review_radius"}
	case !e.PatternMappingConfirmed:
		return CandidateReview{"ambiguous", "operational_pattern_not_confirmed"}
	case e.EligibleCount > 1 || e.OppositeDirectionServed || (e.ExistingCanonicalStopID != nil && !same):
		return CandidateReview{"ambiguous", "multiple_candidates_or_direction_or_existing_reference_conflict"}
	default:
		return CandidateReview{"candidate", "requires_independent_identity_evidence_and_explicit_review"}
	}
}
