package api

import (
	"net/http"

	"go.laravel.com/model"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/models"
	"app/repositories"
)

func Favorites(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	if user == nil {
		return message(http.StatusUnauthorized, "Unauthenticated.")
	}
	favorites, err := (repositories.Favorite{}).GetByUser(r, user.ID)
	if err != nil {
		return web.Fail(err)
	}
	return success("Favoritos recuperados com sucesso.", favorites)
}

func StoreFavorite(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	if user == nil {
		return message(http.StatusUnauthorized, "Unauthenticated.")
	}
	var form struct {
		LineID *int64 `json:"line_id"`
	}
	if err := r.ValidateInto(&form, rule.Field(&form.LineID, rule.Required.Message("O ID da linha é obrigatório."),
		rule.Message(model.Exists[models.Line](), "A linha informada não existe.")).Invalid("O ID da linha deve ser um número inteiro.")); err != nil {
		return web.Fail(err)
	}
	favorite, err := (repositories.Favorite{}).Create(r, user.ID, *form.LineID)
	if err != nil {
		return web.Fail(err)
	}
	return success("Favorito adicionado com sucesso.", favorite).WithStatus(http.StatusCreated)
}

func DeleteFavorite(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	if user == nil {
		return message(http.StatusUnauthorized, "Unauthenticated.")
	}
	id, err := r.PathInt("id")
	if err != nil {
		return web.Fail(err)
	}
	deleted, err := (repositories.Favorite{}).DeleteByUser(r, user.ID, id)
	if err != nil {
		return web.Fail(err)
	}
	if !deleted {
		return message(http.StatusNotFound, "Favorito não encontrado.")
	}
	return message(http.StatusOK, "Favorito removido com sucesso.")
}
