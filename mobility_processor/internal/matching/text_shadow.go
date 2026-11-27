package matching

import (
	"cmp"
	"slices"
	"strings"

	"golang.org/x/text/unicode/norm"
)

type TextShadowCandidate struct {
	RouteID       int64  `json:"route_id"`
	PatternID     int64  `json:"pattern_id,omitempty"`
	AgencyID      int64  `json:"gtfs_agency_id"`
	DirectionID   *int64 `json:"gtfs_direction_id"`
	HeadSign      string `json:"gtfs_headsign"`
	ExpectedMatch bool   `json:"expected_match"`
	OppositeMatch bool   `json:"opposite_match"`
}

type TextShadowAssessment struct {
	FeedVersionID      int64                 `json:"feed_version_id"`
	Provider           string                `json:"provider"`
	LineID             int64                 `json:"line_id"`
	Code               string                `json:"code"`
	CL                 int64                 `json:"cl"`
	SL                 *int64                `json:"sl"`
	Circular           bool                  `json:"is_circular"`
	TP                 string                `json:"tp"`
	TS                 string                `json:"ts"`
	Expected           string                `json:"expected_headsign"`
	Opposite           string                `json:"opposite_headsign"`
	Candidates         []TextShadowCandidate `json:"candidates"`
	Category           string                `json:"category"`
	Reciprocity        string                `json:"reciprocity"`
	ReciprocalLineID   int64                 `json:"reciprocal_line_id,omitempty"`
	ConflictingLineIDs []int64               `json:"conflicting_line_ids,omitempty"`
	Proposed           *TextShadowCandidate  `json:"proposed_pattern,omitempty"`
	AbstentionReason   string                `json:"abstention_reason,omitempty"`
}

const textDistinctPair = "par_textual_distinto"

type textScope struct {
	provider string
	feed     int64
	code     string
}

type textPatternKey struct {
	route   int64
	pattern int64
}

func (c TextShadowCandidate) key() textPatternKey {
	return textPatternKey{c.RouteID, c.PatternID}
}

type textAssessment struct {
	TextShadowAssessment
	expectedMatches     []TextShadowCandidate
	oppositeMatches     []TextShadowCandidate
	incompleteHeadsigns bool
}

// AssessTextShadow evaluates the full set of peers in each provider/feed/code
// group. A route with no patterns is represented by a Candidate with PatternID 0.
func AssessTextShadow(lines []LineToMatch, candidates []Candidate) []TextShadowAssessment {
	byScope := make(map[textScope][]Candidate)
	for _, c := range candidates {
		scope := textScope{c.Provider, c.FeedVersionID, c.ShortName}
		byScope[scope] = append(byScope[scope], c)
	}
	groups := make(map[textScope][]*textAssessment)
	assessments := make([]textAssessment, len(lines))
	for i, l := range lines {
		scope := textScope{l.Provider, l.SelectedFeedVersionID, l.Code}
		assessments[i] = assessText(l, byScope[scope])
		groups[scope] = append(groups[scope], &assessments[i])
	}
	for _, group := range groups {
		assessTextPeers(group)
	}
	results := make([]TextShadowAssessment, len(assessments))
	for i := range assessments {
		results[i] = assessments[i].TextShadowAssessment
	}
	return results
}

func assessText(l LineToMatch, candidates []Candidate) textAssessment {
	a := textAssessment{TextShadowAssessment: TextShadowAssessment{
		FeedVersionID: l.SelectedFeedVersionID, Provider: l.Provider, LineID: l.LineID,
		Code: l.Code, CL: l.SptransLineID, Circular: l.Circular,
		TP: l.Origin, TS: l.SecondaryLabel, Candidates: make([]TextShadowCandidate, 0, len(candidates)),
	}}
	if l.Direction.Valid {
		a.SL = &l.Direction.Int64
		switch *a.SL {
		case 1:
			a.Expected, a.Opposite = a.TP, a.TS
		case 2:
			a.Expected, a.Opposite = a.TS, a.TP
		}
	}
	expected, opposite := normalizeTextHeadSign(a.Expected), normalizeTextHeadSign(a.Opposite)
	routes := map[int64]struct{}{}
	patternCount, headsignCount := 0, 0
	for _, c := range candidates {
		routes[c.RouteID] = struct{}{}
		row := TextShadowCandidate{
			RouteID: c.RouteID, PatternID: c.PatternID, AgencyID: c.AgencyID, HeadSign: c.HeadSign,
		}
		if c.DirectionID.Valid {
			direction := c.DirectionID.Int64
			row.DirectionID = &direction
		}
		if c.PatternID > 0 {
			patternCount++
			headsign := normalizeTextHeadSign(c.HeadSign)
			if headsign != "" {
				headsignCount++
				row.ExpectedMatch = headsign == expected
				row.OppositeMatch = headsign == opposite
			}
			if row.ExpectedMatch {
				a.expectedMatches = append(a.expectedMatches, row)
			}
			if row.OppositeMatch {
				a.oppositeMatches = append(a.oppositeMatches, row)
			}
		}
		a.Candidates = append(a.Candidates, row)
	}
	slices.SortFunc(a.Candidates, func(left, right TextShadowCandidate) int {
		return cmp.Or(cmp.Compare(left.RouteID, right.RouteID), cmp.Compare(left.PatternID, right.PatternID))
	})
	a.incompleteHeadsigns = headsignCount < patternCount
	switch {
	case l.Provider != "sptrans" || l.SelectedFeedVersionID <= 0 || l.SptransLineID <= 0 || l.LineID <= 0 || strings.TrimSpace(l.Code) == "":
		a.Category = "identidade_operacional_invalida"
	case len(routes) == 0:
		a.Category = "sem_rota_exata"
	case patternCount == 0:
		a.Category = "rota_sem_pattern"
	case expected == "":
		a.Category = "letreiro_esperado_ausente"
	case headsignCount == 0:
		a.Category = "headsign_gtfs_ausente"
	case expected == opposite:
		a.Category = "destinos_indistintos"
	case len(a.expectedMatches) > 1:
		a.Category = "empate_esperado"
	case len(routes) > 1:
		a.Category = "rotas_exatas_concorrentes"
	case len(a.expectedMatches) == 1 && len(a.oppositeMatches) == 1:
		a.Category = textDistinctPair
	case len(a.expectedMatches) == 1 && len(a.oppositeMatches) > 1:
		a.Category = "oposto_com_empate"
	case len(a.expectedMatches) == 1 && opposite == "":
		a.Category = "oposto_ausente_no_catalogo"
	case len(a.expectedMatches) == 1:
		a.Category = "unico_sem_match_oposto"
	case len(a.oppositeMatches) > 0:
		a.Category = "somente_letreiro_oposto"
	default:
		a.Category = "sem_correspondencia"
	}
	return a
}

func assessTextPeers(group []*textAssessment) {
	claims := map[textPatternKey][]*textAssessment{}
	bySL := map[int64][]*textAssessment{}
	for _, a := range group {
		if a.Category == "identidade_operacional_invalida" || a.SL == nil || (*a.SL != 1 && *a.SL != 2) {
			continue
		}
		bySL[*a.SL] = append(bySL[*a.SL], a)
		for _, c := range a.expectedMatches {
			claims[c.key()] = append(claims[c.key()], a)
		}
	}
	for _, a := range group {
		for _, c := range a.expectedMatches {
			for _, peer := range claims[c.key()] {
				if a.LineID != peer.LineID && a.CL != peer.CL {
					a.ConflictingLineIDs = append(a.ConflictingLineIDs, peer.LineID)
				}
			}
		}
		slices.Sort(a.ConflictingLineIDs)
		a.ConflictingLineIDs = slices.Compact(a.ConflictingLineIDs)
		if len(a.ConflictingLineIDs) > 0 && len(a.expectedMatches) == 1 && a.Category != "destinos_indistintos" {
			a.Category = "pattern_disputado_por_letreiro"
		}
	}
	for _, a := range group {
		a.setReciprocity(bySL)
	}
}

func (a *textAssessment) setReciprocity(bySL map[int64][]*textAssessment) {
	var peer *textAssessment
	a.Reciprocity = "nao_demonstrada"
	switch {
	case len(a.ConflictingLineIDs) > 0:
		a.Reciprocity = "pattern_disputado"
	case len(bySL[1]) > 1 || len(bySL[2]) > 1:
		a.Reciprocity = "grupo_com_multiplos_cls_por_sl"
	case len(bySL[1]) == 0 || len(bySL[2]) == 0:
		a.Reciprocity = "grupo_sem_os_dois_sentidos"
	case a.Category == textDistinctPair:
		peer = bySL[2][0]
		if *a.SL == 2 {
			peer = bySL[1][0]
		}
		if a.CL != peer.CL && a.LineID != peer.LineID && peer.Category == textDistinctPair &&
			a.expectedMatches[0].key() == peer.oppositeMatches[0].key() &&
			a.oppositeMatches[0].key() == peer.expectedMatches[0].key() {
			expected, opposite := a.expectedMatches[0], a.oppositeMatches[0]
			if expected.DirectionID != nil && opposite.DirectionID != nil && *expected.DirectionID != *opposite.DirectionID {
				a.Reciprocity = "reciproca"
				a.ReciprocalLineID = peer.LineID
			} else {
				a.Reciprocity = "direcoes_gtfs_nao_distintas_ou_ausentes"
			}
		}
	}
	switch {
	case a.Category != textDistinctPair:
		a.AbstentionReason = a.Category
	case a.Circular:
		a.AbstentionReason = "circular_requer_revisao"
	case a.Reciprocity != "reciproca":
		a.AbstentionReason = a.Reciprocity
	case peer.Circular:
		a.AbstentionReason = "circular_requer_revisao"
	case a.incompleteHeadsigns:
		a.AbstentionReason = "headsign_gtfs_parcial"
	default:
		a.Proposed = &a.expectedMatches[0]
	}
}

// Use the same Latin normalization as the catalog diagnostic. Punctuation
// separates tokens and numbers are preserved.
func normalizeTextHeadSign(label string) string {
	folded := strings.Map(func(r rune) rune {
		switch {
		case r >= '\u0300' && r <= '\u036F':
			return -1
		case r >= 'A' && r <= 'Z':
			return r + ('a' - 'A')
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			return r
		default:
			return ' '
		}
	}, norm.NFD.String(label))
	return strings.Join(strings.Fields(folded), " ")
}
