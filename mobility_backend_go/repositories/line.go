package repositories

import (
	"context"
	"errors"

	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/pagination"

	"app/models"
)

type Line struct{}

func (Line) Search(ctx context.Context, term *string, page pagination.Page) (*pagination.Paginator[models.Line], error) {
	query := model.Query[models.Line]()
	if term != nil && *term != "" && *term != "0" {
		pattern := "%" + *term + "%"
		query = query.WhereGroup(func(group *model.Builder[models.Line]) *model.Builder[models.Line] {
			return group.Where("code", "like", pattern).
				OrWhere("name", "like", pattern).
				OrWhere("origin", "like", pattern).
				OrWhere("destination", "like", pattern)
		})
	}
	return query.OrderBy("code").Paginate(ctx, page)
}

func (Line) FindByID(ctx context.Context, id int64) (*models.Line, error) {
	return optionalLine(model.Query[models.Line]().Find(ctx, id))
}

func (Line) FindBySPTransID(ctx context.Context, id int64) (*models.Line, error) {
	return optionalLine(model.Query[models.Line]().WhereEq("sptrans_id", id).First(ctx))
}

func (Line) FindByCodeAndDirection(ctx context.Context, code string, direction int) (*models.Line, error) {
	lines, err := model.Query[models.Line]().WhereEq("provider", "sptrans").
		WhereEq("code", code).WhereEq("sptrans_direction", direction).Limit(2).Get(ctx)
	if err != nil || len(lines) != 1 {
		return nil, err
	}
	return &lines[0], nil
}

func optionalLine(line models.Line, err error) (*models.Line, error) {
	if _, missing := errors.AsType[*db.NotFoundError](err); missing {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &line, nil
}

// Catalog returns the same operational rows as Search without a term.
func (Line) Catalog(ctx context.Context) ([]models.Line, error) {
	const query = `SELECT id, code, name, provider, sptrans_id, sptrans_direction,
		headsign_primary_to_secondary, headsign_secondary_to_primary
		FROM public.lines ORDER BY code, id`
	return db.Select[models.Line](ctx, query)
}
