package gtfsstudio

import (
	"encoding/json"

	"mobility_processor/internal/sptrans"
)

type lineIdentity struct {
	ID       int64   `json:"id"`
	CL       *int64  `json:"cl"`
	SL       *int64  `json:"sl"`
	Code     string  `json:"code"`
	TP       *string `json:"tp"`
	TS       *string `json:"ts"`
	Circular *bool   `json:"is_circular"`
}

type lineSemantics struct {
	lineIdentity
	sptrans.LineLabels
	Origin      *string `json:"origin"`
	Destination *string `json:"destination"`
}

func (l lineIdentity) semantics() lineSemantics {
	var tp, ts string
	var sl int64
	if l.TP != nil {
		tp = *l.TP
	}
	if l.TS != nil {
		ts = *l.TS
	}
	if l.SL != nil {
		sl = *l.SL
	}
	labels := sptrans.DescribeLine(tp, ts, sl)
	labels.Provenance = "sptrans_tp_ts_sl_admin_preview_v1"
	return lineSemantics{lineIdentity: l, LineLabels: labels, Origin: labels.ExpectedOrigin, Destination: labels.ExpectedDestination}
}

func catalogWithLineSemantics(payload []byte) (map[string]json.RawMessage, error) {
	var result map[string]json.RawMessage
	if err := json.Unmarshal(payload, &result); err != nil {
		return nil, err
	}
	var lines []lineIdentity
	if err := json.Unmarshal(result["lines"], &lines); err != nil {
		return nil, err
	}
	oriented := make([]lineSemantics, 0, len(lines))
	for _, line := range lines {
		oriented = append(oriented, line.semantics())
	}
	encoded, err := json.Marshal(oriented)
	if err != nil {
		return nil, err
	}
	result["lines"] = encoded
	return result, nil
}
