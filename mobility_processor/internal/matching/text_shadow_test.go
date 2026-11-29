package matching

import (
	"database/sql"
	"slices"
	"testing"
)

func shadowDirection(direction int64) sql.NullInt64 {
	return sql.NullInt64{Int64: direction, Valid: true}
}

func shadowLine(id, cl, sl int64, code, tp, ts string) LineToMatch {
	return LineToMatch{
		LineID: id, SptransLineID: cl, Direction: shadowDirection(sl),
		Provider: "sptrans", SelectedFeedVersionID: 1, Code: code, Origin: tp, SecondaryLabel: ts,
	}
}

func shadowCandidate(route, pattern, direction int64, code, headsign string) Candidate {
	return Candidate{
		RouteID: route, PatternID: pattern, DirectionID: shadowDirection(direction),
		Provider: "sptrans", FeedVersionID: 1, ShortName: code, HeadSign: headsign,
	}
}

func TestTextShadowKnownLinks(t *testing.T) {
	// Standalone catalog fixtures with the operator's known IDs; no mapping
	// decision is passed to the evaluator.
	lines := []LineToMatch{
		shadowLine(735, 1091, 1, "373T-10", "METRÔ BRESSER", "JD. ITÁPOLIS"),
		shadowLine(736, 33859, 2, "373T-10", "METRÔ BRESSER", "JD. ITÁPOLIS"),
		shadowLine(1, 2506, 1, "8000-1", "PÇA. RAMOS DE AZEVEDO", "TERM. LAPA"),
		shadowLine(2, 35274, 2, "8000-1", "PÇA. RAMOS DE AZEVEDO", "TERM. LAPA"),
	}
	candidates := []Candidate{
		shadowCandidate(360, 617, 0, "373T-10", "Metrô Bresser"),
		shadowCandidate(360, 618, 1, "373T-10", "Jd. Itápolis"),
		shadowCandidate(971, 1655, 0, "8000-1", "Pça. Ramos De Azevedo"),
		shadowCandidate(971, 1656, 1, "8000-1", "Term. Lapa"),
	}
	results := AssessTextShadow(lines, candidates)
	peerIDs := []int64{736, 735, 2, 1}
	for i, a := range results {
		want := candidates[i]
		if a.LineID != lines[i].LineID || a.CL != lines[i].SptransLineID || a.SL == nil ||
			*a.SL != lines[i].Direction.Int64 || a.Category != textDistinctPair ||
			a.Reciprocity != "reciproca" || a.ReciprocalLineID != peerIDs[i] ||
			a.Proposed == nil || a.Proposed.RouteID != want.RouteID || a.Proposed.PatternID != want.PatternID ||
			a.Proposed.DirectionID == nil || *a.Proposed.DirectionID != want.DirectionID.Int64 ||
			a.AbstentionReason != "" {
			t.Errorf("line %d: %+v, want reciprocal proposal for pattern %d", a.LineID, a, want.PatternID)
		}
	}
}

func TestTextShadowUsesCandidateDirectionAndScope(t *testing.T) {
	lines := []LineToMatch{
		shadowLine(1, 11, 1, "0100-10", "  PRAÇA–SÃO\tJOÃO, 2 ", "Est. Ação"),
		shadowLine(2, 22, 2, "0100-10", "  PRAÇA–SÃO\tJOÃO, 2 ", "Est. Ação"),
	}
	candidates := []Candidate{
		shadowCandidate(7, 72, 0, "0100-10", "EST AC\u0327A\u0303O"),
		shadowCandidate(7, 71, 1, "0100-10", "Praca Sao Joao (2)"),
		shadowCandidate(8, 81, 0, "100-10", "Praça São João 2"),
		shadowCandidate(9, 91, 0, "0100-21", "Praça São João 2"),
	}
	otherFeed := shadowCandidate(9, 92, 0, "0100-10", "Praça São João 2")
	otherFeed.FeedVersionID = 2
	otherProvider := shadowCandidate(9, 93, 0, "0100-10", "Praça São João 2")
	otherProvider.Provider = "other"
	candidates = append(candidates, otherFeed, otherProvider)

	report := AssessTextShadow(lines, candidates)
	for i, want := range []int64{1, 0} {
		a := report[i]
		if len(a.Candidates) != 2 || a.Candidates[0].PatternID != 71 ||
			a.Proposed == nil || a.Proposed.DirectionID == nil || *a.Proposed.DirectionID != want {
			t.Errorf("line %d: %+v, want two candidates with proposed direction %d", a.LineID, a, want)
		}
	}
	if report[0].Expected != lines[0].Origin || report[1].Opposite != lines[1].Origin {
		t.Fatal("original catalog labels were not preserved")
	}
}

func TestTextShadowClassifiesAbstentionAndPreservesVariants(t *testing.T) {
	line := shadowLine(1, 11, 1, "100-10", "Terminal A", "Terminal B")
	expected := shadowCandidate(7, 71, 0, line.Code, "Terminal A")
	opposite := shadowCandidate(7, 72, 1, line.Code, "Terminal B")
	tests := []struct {
		name, category    string
		tp, ts            string
		candidates        []Candidate
		wantExpectedCount int
	}{
		{"no route", "sem_rota_exata", line.Origin, line.SecondaryLabel, nil, 0},
		{"route only", "rota_sem_pattern", line.Origin, line.SecondaryLabel,
			[]Candidate{{RouteID: 7, Provider: line.Provider, FeedVersionID: 1, ShortName: line.Code}}, 0},
		{"empty TP", "letreiro_esperado_ausente", " . ", line.SecondaryLabel, []Candidate{opposite}, 0},
		{"empty GTFS headsign", "headsign_gtfs_ausente", line.Origin, line.SecondaryLabel,
			[]Candidate{shadowCandidate(7, 71, 0, line.Code, "...")}, 0},
		{"same destination", "destinos_indistintos", "Términal A!", "Terminal  A", []Candidate{expected}, 1},
		{"opposite missing in catalog", "oposto_ausente_no_catalogo", line.Origin, "", []Candidate{expected}, 1},
		{"opposite not matched", "unico_sem_match_oposto", line.Origin, line.SecondaryLabel, []Candidate{expected}, 1},
		{"opposite only", "somente_letreiro_oposto", line.Origin, line.SecondaryLabel, []Candidate{opposite}, 0},
		{"no fuzzy equivalence", "sem_correspondencia", "Term. A", line.SecondaryLabel, []Candidate{expected}, 0},
		{"variants at expected destination", "empate_esperado", line.Origin, line.SecondaryLabel,
			[]Candidate{expected, shadowCandidate(7, 73, 0, line.Code, "Terminal A"), opposite}, 2},
		{"variants at opposite destination", "oposto_com_empate", line.Origin, line.SecondaryLabel,
			[]Candidate{expected, opposite, shadowCandidate(7, 74, 1, line.Code, "Terminal B")}, 1},
		{"competing routes", "rotas_exatas_concorrentes", line.Origin, line.SecondaryLabel,
			[]Candidate{expected, shadowCandidate(8, 81, 1, line.Code, "Terminal B")}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := line
			l.Origin, l.SecondaryLabel = tt.tp, tt.ts
			a := AssessTextShadow([]LineToMatch{l}, tt.candidates)[0]
			matchCount := 0
			for _, c := range a.Candidates {
				if c.ExpectedMatch {
					matchCount++
				}
			}
			if a.Category != tt.category || a.AbstentionReason != tt.category || a.Proposed != nil ||
				len(a.Candidates) != len(tt.candidates) || matchCount != tt.wantExpectedCount {
				t.Fatalf("unexpected assessment: %+v", a)
			}
		})
	}
}

func TestTextShadowPairsAndConflicts(t *testing.T) {
	a := shadowLine(1, 11, 1, "100-10", "Terminal A", "Terminal B")
	b := shadowLine(2, 22, 2, a.Code, a.Origin, a.SecondaryLabel)
	candidates := []Candidate{
		shadowCandidate(7, 71, 0, a.Code, "Terminal A"),
		shadowCandidate(7, 72, 1, a.Code, "Terminal B"),
	}
	t.Run("single SL in catalog", func(t *testing.T) {
		result := AssessTextShadow([]LineToMatch{a}, candidates)[0]
		if result.Category != textDistinctPair || result.Proposed != nil ||
			result.Reciprocity != "grupo_sem_os_dois_sentidos" {
			t.Fatalf("unexpected assessment: %+v", result)
		}
	})
	t.Run("circular pair", func(t *testing.T) {
		circular := a
		circular.Circular = true
		for _, result := range AssessTextShadow([]LineToMatch{circular, b}, candidates) {
			if result.Reciprocity != "reciproca" || result.Proposed != nil ||
				result.AbstentionReason != "circular_requer_revisao" {
				t.Errorf("unexpected assessment: %+v", result)
			}
		}
	})
	t.Run("same pattern claimed by both CLs", func(t *testing.T) {
		conflict := b
		conflict.Origin, conflict.SecondaryLabel = b.SecondaryLabel, b.Origin
		results := AssessTextShadow([]LineToMatch{a, conflict}, candidates)
		for i, want := range []int64{2, 1} {
			result := results[i]
			if result.Category != "pattern_disputado_por_letreiro" || result.Proposed != nil ||
				!slices.Equal(result.ConflictingLineIDs, []int64{want}) {
				t.Errorf("unexpected assessment: %+v", result)
			}
		}
	})
	t.Run("three CLs do not force a reciprocal assignment", func(t *testing.T) {
		third := shadowLine(3, 33, 1, a.Code, "Different", "Other")
		for _, result := range AssessTextShadow([]LineToMatch{a, b, third}, candidates) {
			if result.Reciprocity != "grupo_com_multiplos_cls_por_sl" || result.Proposed != nil {
				t.Errorf("unexpected assessment: %+v", result)
			}
		}
	})
	t.Run("distinct textual results are not necessarily reciprocal", func(t *testing.T) {
		peer := b
		peer.Origin, peer.SecondaryLabel = "Terminal C", "Terminal D"
		patterns := append(slices.Clone(candidates),
			shadowCandidate(7, 73, 0, a.Code, "Terminal C"),
			shadowCandidate(7, 74, 1, a.Code, "Terminal D"))
		for _, result := range AssessTextShadow([]LineToMatch{a, peer}, patterns) {
			if result.Category != textDistinctPair || result.Reciprocity != "nao_demonstrada" ||
				result.Proposed != nil || len(result.Candidates) != 4 {
				t.Errorf("unexpected assessment: %+v", result)
			}
		}
	})
	t.Run("unlabelled competing variant prevents a proposal", func(t *testing.T) {
		patterns := append(slices.Clone(candidates), shadowCandidate(7, 73, 0, a.Code, ""))
		for _, result := range AssessTextShadow([]LineToMatch{a, b}, patterns) {
			if result.Category != textDistinctPair || len(result.Candidates) != 3 ||
				result.Proposed != nil || result.AbstentionReason != "headsign_gtfs_parcial" {
				t.Errorf("unexpected assessment: %+v", result)
			}
		}
	})
	t.Run("incomplete or identical GTFS directions", func(t *testing.T) {
		for _, direction := range []sql.NullInt64{{}, shadowDirection(0)} {
			patterns := slices.Clone(candidates)
			patterns[1].DirectionID = direction
			for _, result := range AssessTextShadow([]LineToMatch{a, b}, patterns) {
				if result.Category != textDistinctPair || result.Proposed != nil ||
					result.Reciprocity != "direcoes_gtfs_nao_distintas_ou_ausentes" {
					t.Errorf("unexpected assessment: %+v", result)
				}
			}
		}
	})
}
