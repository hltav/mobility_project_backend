package repositories

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

type Favorite struct{}

func (Favorite) GetByUser(ctx context.Context, userID int64) ([]models.Favorite, error) {
	return model.Query[models.Favorite]().With("line").WhereEq("user_id", userID).Latest("created_at").Get(ctx)
}

func (Favorite) Create(ctx context.Context, userID, lineID int64) (models.Favorite, error) {
	favorite, _, err := model.FirstOrCreate[models.Favorite](ctx, db.Values{
		"user_id": userID, "line_id": lineID,
	}, nil)
	return favorite, err
}

func (Favorite) DeleteByUser(ctx context.Context, userID, favoriteID int64) (bool, error) {
	deleted, err := model.Query[models.Favorite]().WhereEq("id", favoriteID).WhereEq("user_id", userID).Delete(ctx)
	return deleted > 0, err
}
