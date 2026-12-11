package services

import (
	"context"
	"errors"

	"go.laravel.com/model"
	"go.laravel.com/pagination"

	"app/dto"
	"app/models"
	"app/repositories"
)

type LineWithBuses struct {
	Line  dto.Line  `json:"line"`
	Buses []dto.Bus `json:"buses"`
}

type LegacyStopLine struct {
	ID             int64  `json:"id"`
	Code           string `json:"code"`
	Name           string `json:"name"`
	SPTransID      *int64 `json:"sptrans_id"`
	ResolvedLineID *int64 `json:"resolved_line_id"`
	Direction      int    `json:"direction"`
}

type LegacyLineStop struct {
	SPTransCode *int64   `json:"sptrans_code"`
	Name        string   `json:"name"`
	Address     *string  `json:"address"`
	Lat         *float64 `json:"lat"`
	Lng         *float64 `json:"lng"`
	UpdatedAt   *string  `json:"updated_at"`
}

type LineStops struct {
	Line     LegacyStopLine   `json:"line"`
	Stops    []LegacyLineStop `json:"stops"`
	Source   string           `json:"source"`
	Status   string           `json:"status"`
	Official bool             `json:"official"`
	Ordered  bool             `json:"ordered"`
}

func (s *Services) SearchLines(ctx context.Context, term *string, page pagination.Page) (*pagination.Paginator[models.Line], error) {
	if page.Size == 0 {
		page.Size = 15
	}
	return (repositories.Line{}).Search(ctx, term, page)
}
func (s *Services) FindLineWithBuses(ctx context.Context, lineID int64) (*LineWithBuses, error) {
	line, err := (repositories.Line{}).FindByID(ctx, lineID)
	if err != nil || line == nil {
		return nil, err
	}

	buses, err := s.busPositionsForModel(ctx, line)
	if err != nil {
		return nil, err
	}

	converted, err := dto.LineFromModel(*line)
	if err != nil {
		return nil, err
	}

	return &LineWithBuses{Line: converted, Buses: buses}, nil
}

func (s *Services) BusPositionsForLine(ctx context.Context, lineID int64) ([]dto.Bus, error) {
	line, err := (repositories.Line{}).FindByID(ctx, lineID)
	if err != nil {
		return nil, err
	}

	return s.busPositionsForModel(ctx, line)
}

func (s *Services) busPositionsForModel(ctx context.Context, line *models.Line) ([]dto.Bus, error) {
	if line == nil {
		return []dto.Bus{}, nil
	}

	if line.SPTransID == nil {
		return nil, errors.New("bus positions require sptrans_id")
	}

	raw, err := s.GetBusPositions(ctx, *line.SPTransID)
	if err != nil {
		return nil, err
	}

	buses := make([]dto.Bus, 0, len(raw))

	for _, observation := range raw {
		bus, err := dto.BusFromProcessor(observation)
		if err != nil {
			return nil, err
		}

		buses = append(buses, bus)
	}

	return buses, nil
}

func (s *Services) StopsForLine(ctx context.Context, lineID int64, direction *int) (*LineStops, error) {
	lines := repositories.Line{}
	requested, err := lines.FindByID(ctx, lineID)
	if err != nil || requested == nil {
		return nil, err
	}
	dir := 0
	if requested.SPTransDirection != nil {
		dir = int(*requested.SPTransDirection)
	}
	resolved := requested
	if direction != nil && dir != *direction {
		dir = *direction
		resolved, err = lines.FindByCodeAndDirection(ctx, requested.Code, dir)
		if err != nil {
			return nil, err
		}
	}
	result := &LineStops{
		Line:  LegacyStopLine{ID: requested.ID, Code: requested.Code, Name: requested.Name, Direction: dir},
		Stops: []LegacyLineStop{}, Source: "database", Status: "direction_unavailable",
	}
	if resolved == nil {
		return result, nil
	}
	result.Status = "legacy_unordered"
	result.Line.SPTransID, result.Line.ResolvedLineID = resolved.SPTransID, &resolved.ID
	stops, err := model.Related[models.BusStop](resolved, "bus_stops").Get(ctx)
	if err != nil {
		return nil, err
	}
	for _, stop := range stops {
		code, err := stop.SPTransCode(ctx)
		if err != nil {
			return nil, err
		}
		var updatedAt *string
		if stop.UpdatedAt != nil {
			updatedAt = new(stop.UpdatedAt.UTC().Format("2006-01-02T15:04:05.000000Z"))
		}
		result.Stops = append(result.Stops, LegacyLineStop{
			SPTransCode: code, Name: stop.Name, Address: stop.Address,
			Lat: stop.Latitude, Lng: stop.Longitude, UpdatedAt: updatedAt,
		})
	}
	return result, nil
}

func (s *Services) LineCatalog(ctx context.Context) (dto.LineCatalog, error) {
	lines, err := (repositories.Line{}).Catalog(ctx)
	if err != nil {
		return dto.LineCatalog{}, err
	}
	// A line has no feed source in the current schema. Mappings associate it
	// with patterns from potentially multiple feeds, independently of the line.
	records := make([]dto.LineCatalogRecord, 0, len(lines))
	for _, line := range lines {
		records = append(records, dto.LineCatalogRecordFromModel(line))
	}
	return dto.LineCatalog{Total: len(records), Records: records}, nil
}
