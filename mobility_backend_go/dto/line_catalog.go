package dto

import "app/models"

type LineCatalogRecord struct {
	ID           int64   `json:"id"`
	Code         string  `json:"code"`
	Name         string  `json:"name"`
	Origin       *string `json:"origin"`
	Destination  *string `json:"destination"`
	Provider     string  `json:"provider"`
	SPTransID    *int64  `json:"sptrans_id"`
	FeedSourceID *int64  `json:"feed_source_id"`
}

type LineCatalog struct {
	Total   int                 `json:"total"`
	Records []LineCatalogRecord `json:"records"`
}

func LineCatalogRecordFromModel(line models.Line) LineCatalogRecord {
	record := LineCatalogRecord{
		ID: line.ID, Code: line.Code, Name: line.Name,
		Origin: line.HeadsignPrimaryToSecondary, Destination: line.HeadsignSecondaryToPrimary,
		Provider: line.Provider, SPTransID: line.SPTransID,
	}
	if presentation := line.Presentation(); presentation != nil {
		record.Name, record.Origin, record.Destination = presentation.Name, &presentation.Origin, &presentation.Destination
	}
	return record
}
