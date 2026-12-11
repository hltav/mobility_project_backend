package services

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc32"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/str"

	"app/models"
	"app/support/stopprofile"
)

const sanctumUserType = "App\\Models\\User"

const sanctumTokenLifetime = 7 * 24 * time.Hour

type Auth struct {
	TokenPrefix string
}

type Authentication struct {
	User  models.User `json:"user"`
	Token string      `json:"token"`
}

type GoogleUser struct {
	ID     string
	Name   string
	Email  string
	Avatar *string
}

func (a Auth) Login(ctx context.Context, email, password string) (*Authentication, error) {
	profile := stopprofile.From(ctx)
	finish := profile.Time("user_lookup")
	user, err := model.Query[models.User]().WhereEq("email", email).First(ctx)
	finish()
	if err != nil {
		if _, missing := errors.AsType[*db.NotFoundError](err); !missing {
			return nil, err
		}
	}
	var hashed string
	if user.Password != nil {
		hashed = *user.Password
	}
	finish = profile.Time("password_verify")
	verified, verifyErr := From(ctx).Passwords.Verify(ctx, password, hashed)
	finish()
	if verifyErr != nil {
		return nil, verifyErr
	}
	if !verified {
		return nil, nil
	}
	finish = profile.Time("token_issue")
	result, err := a.issueToken(ctx, user)
	finish()
	return result, err
}

func (a Auth) LoginWithGoogle(ctx context.Context, google GoogleUser) (*Authentication, error) {
	user, err := model.Query[models.User]().WhereEq("google_id", google.ID).OrWhereEq("email", google.Email).First(ctx)
	if _, missing := errors.AsType[*db.NotFoundError](err); missing {
		user = models.User{Name: google.Name, Email: google.Email, GoogleID: &google.ID, Avatar: google.Avatar}
		if err := model.Create(ctx, &user); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	} else if user.GoogleID == nil || *user.GoogleID == "" || *user.GoogleID == "0" {
		if err := model.Update(ctx, &user, db.Values{"google_id": google.ID, "avatar": google.Avatar}); err != nil {
			return nil, err
		}
	}
	return a.issueToken(ctx, user)
}

func (a Auth) Register(ctx context.Context, name, email, password string) (*Authentication, error) {
	hashed, err := From(ctx).Passwords.Hash(ctx, password)
	if err != nil {
		return nil, err
	}
	user := models.User{Name: name, Email: email, Password: &hashed}
	if err := model.Create(ctx, &user); err != nil {
		return nil, err
	}
	return a.issueToken(ctx, user)
}

func (Auth) Logout(ctx context.Context, user models.User) error {
	_, err := db.Table("public.personal_access_tokens").
		WhereEq("tokenable_type", sanctumUserType).WhereEq("tokenable_id", user.ID).Delete(ctx)
	return err
}

func (a Auth) issueToken(ctx context.Context, user models.User) (*Authentication, error) {
	plain, digest := sanctumToken(a.TokenPrefix, str.Random(40))
	now := date.Now(ctx)
	id, err := db.Table("public.personal_access_tokens").InsertGetID(ctx, db.Values{
		"tokenable_type": sanctumUserType, "tokenable_id": user.ID, "name": "api-token",
		"token": digest, "abilities": `["*"]`, "created_at": now, "updated_at": now,
		"expires_at": now.Add(sanctumTokenLifetime),
	})
	if err != nil {
		return nil, err
	}
	return &Authentication{User: user, Token: fmt.Sprintf("%d|%s", id, plain)}, nil
}

func sanctumToken(prefix, entropy string) (plain, digest string) {
	plain = fmt.Sprintf("%s%s%08x", prefix, entropy, crc32.ChecksumIEEE([]byte(entropy)))
	hash := sha256.Sum256([]byte(plain))
	return plain, hex.EncodeToString(hash[:])
}
