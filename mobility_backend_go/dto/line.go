package dto

import (
	"errors"
	"strings"

	"app/models"
)

type Line struct {
	ID          int64    `json:"-"`
	Code        string   `json:"code"`
	Name        string   `json:"name"`
	Origin      string   `json:"origin"`
	Destination string   `json:"destination"`
	Circular    bool     `json:"circular"`
	SPTransID   int64    `json:"sptrans_id"`
	OriginLat   *float64 `json:"origin_lat"`
	OriginLng   *float64 `json:"origin_lng"`
	*models.LinePresentationFields
}

type SPTransLine struct {
	CL int64   `json:"cl"`
	LT string  `json:"lt"`
	TP *string `json:"tp"`
	TS *string `json:"ts"`
	SL int     `json:"sl"`
	LC bool    `json:"lc"`
}

func LineFromModel(line models.Line) (Line, error) {
	if line.SPTransID == nil {
		return Line{}, errors.New("line DTO requires sptrans_id")
	}
	lat, lng := line.PresentedOriginCoordinates()
	out := Line{
		ID: line.ID, Code: line.Code, Name: line.Name, Origin: labelValue(line.Origin),
		Destination: labelValue(line.Destination), Circular: line.Circular != nil && *line.Circular,
		SPTransID: *line.SPTransID, OriginLat: lat, OriginLng: lng,
	}
	if presentation := line.Presentation(); presentation != nil {
		out.Name, out.Origin, out.Destination = presentation.Name, presentation.Origin, presentation.Destination
		out.LinePresentationFields = &presentation.LinePresentationFields
	}
	return out, nil
}

func LineFromSPTrans(line SPTransLine) Line {
	fallback := strings.Trim(labelValue(line.TP)+" - "+labelValue(line.TS), " \t\n\r\v\x00")
	presentation := models.PresentLineLabels(line.TP, line.TS, line.SL, fallback)
	return Line{
		Code: line.LT, Name: presentation.Name, Origin: presentation.Origin, Destination: presentation.Destination,
		SPTransID: line.CL, Circular: line.LC, LinePresentationFields: &presentation.LinePresentationFields,
	}
}

func labelValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
