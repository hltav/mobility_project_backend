package factories

import (
	"go.laravel.com/factory"

	"app/models"
)

var User = factory.New(func(fake *factory.Faker) models.User {
	return models.User{
		Name:            fake.Name(),
		Email:           fake.Unique().Email(),
		EmailVerifiedAt: new(fake.Now()),
		// Satisfy the skeleton schema without granting password login to fixtures.
		Password: new("!"),
	}
})

func Unverified(_ *factory.Faker, user *models.User) {
	user.EmailVerifiedAt = nil
}
