package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

type proposal struct {
	FeedVersionID int64  `json:"feed_version_id"`
	LineID        int64  `json:"line_id"`
	Code          string `json:"code"`
	CL            int64  `json:"cl"`
	SL            int    `json:"sl"`
	PatternID     int64  `json:"pattern_id"`
	RouteID       int64  `json:"route_id"`
}

type eligibleCatalog struct {
	feed int64
	byCL map[int64]proposal
}

func readEligible(report io.Reader, ids string) (eligibleCatalog, error) {
	requested := map[int64]bool{}
	if ids != "" {
		for _, field := range strings.Split(ids, ",") {
			id, err := strconv.ParseInt(strings.TrimSpace(field), 10, 64)
			if err != nil || id <= 0 {
				return eligibleCatalog{}, errors.New("--line-ids must contain positive internal IDs")
			}
			requested[id] = false
		}
	}

	catalog := eligibleCatalog{byCL: make(map[int64]proposal)}
	lines := map[int64]bool{}
	decoder := json.NewDecoder(report)
	for record := 1; ; record++ {
		var row struct {
			proposal
			Type     string `json:"type"`
			Status   string `json:"status"`
			Provider string `json:"provider"`
		}
		err := decoder.Decode(&row)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return eligibleCatalog{}, fmt.Errorf("invalid geography report at record %d: %w", record, err)
		}
		if row.Type != "proposal" || row.Status != "ready_for_gps_validation" {
			continue
		}
		if _, selected := requested[row.LineID]; len(requested) > 0 && !selected {
			continue
		}
		if row.FeedVersionID <= 0 || row.LineID <= 0 || row.CL <= 0 || row.PatternID <= 0 || row.RouteID <= 0 ||
			(row.SL != 1 && row.SL != 2) || row.Provider != "sptrans" || strings.TrimSpace(row.Code) == "" {
			return eligibleCatalog{}, fmt.Errorf("invalid eligible proposal at record %d", record)
		}
		if _, exists := catalog.byCL[row.CL]; exists || lines[row.LineID] {
			return eligibleCatalog{}, fmt.Errorf("duplicate eligible identity at record %d", record)
		}
		if catalog.feed != 0 && catalog.feed != row.FeedVersionID {
			return eligibleCatalog{}, errors.New("selected proposals must share the same feed version")
		}
		catalog.feed = row.FeedVersionID
		catalog.byCL[row.CL] = row.proposal
		lines[row.LineID] = true
		if len(requested) > 0 {
			requested[row.LineID] = true
		}
	}
	for id, found := range requested {
		if !found {
			return eligibleCatalog{}, fmt.Errorf("line ID %d is not eligible in the geography report", id)
		}
	}
	if len(catalog.byCL) == 0 {
		return eligibleCatalog{}, errors.New("geography report contains no selected eligible CLs")
	}
	return catalog, nil
}
