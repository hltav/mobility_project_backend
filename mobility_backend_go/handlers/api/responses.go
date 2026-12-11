package api

import (
	"errors"
	"mime"
	"net/http"
	"strings"

	"go.laravel.com/web"
)

func message(status int, text string) *web.Response {
	return web.JSON(map[string]string{"message": text}).WithStatus(status)
}

func data(value any) *web.Response {
	return web.JSON(map[string]any{"data": value})
}

func success(text string, value any) *web.Response {
	return web.JSON(map[string]any{"message": text, "data": value})
}

func noStore(response *web.Response) *web.Response {
	return response.WithHeader("Cache-Control", "no-store")
}

func isJSON(r *web.Request) bool {
	contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return contentType == "application/json" || strings.HasSuffix(contentType, "+json")
}

func phpNonempty(text string) bool { return text != "" && text != "0" }

func queryFailure(err error) *web.Response {
	var invalid *web.InputError
	if errors.As(err, &invalid) {
		return web.JSON(map[string]any{"message": invalid.Error(), "errors": invalid.Fields}).
			WithStatus(http.StatusUnprocessableEntity)
	}
	return web.Fail(err)
}
