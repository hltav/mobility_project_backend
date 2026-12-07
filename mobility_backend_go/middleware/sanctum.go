package middleware

import (
	"context"
	"net/http"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/web"

	"app/models"
	"app/services"
	"app/support/stopprofile"
)

type Sanctum struct {
	Guard services.SanctumGuard
}

type sanctumIdentityKey struct{}

func SanctumIdentity(ctx context.Context) *services.SanctumIdentity {
	identity, _ := ctx.Value(sanctumIdentityKey{}).(*services.SanctumIdentity)
	return identity
}

func (s Sanctum) Handle(r *web.Request, next web.Next) *web.Response {
	finish := stopprofile.From(r).Time("authentication")
	identity, err := s.Guard.Authenticate(r, sanctumBearer(r.Header.Values("Authorization")))
	finish()
	if err != nil {
		return web.Fail(err)
	}
	if identity == nil {
		return web.JSON(map[string]string{"message": "Unauthenticated."}).WithStatus(http.StatusUnauthorized)
	}
	ctx := context.WithValue(r.Context(), sanctumIdentityKey{}, identity)
	return auth.Via(sanctumUser).Handle(r.WithContext(ctx), next)
}

func sanctumUser(r *web.Request) (*models.User, error) {
	return &SanctumIdentity(r).User, nil
}

func sanctumBearer(headers []string) string {
	if len(headers) != 1 {
		return ""
	}
	scheme, value, ok := strings.Cut(headers[0], " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	value = strings.TrimSpace(value)
	if strings.ContainsAny(value, " \t\r\n,") {
		return ""
	}
	return value
}
