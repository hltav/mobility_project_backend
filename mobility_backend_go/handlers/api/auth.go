package api

import (
	"net/http"

	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/models"
	"app/services"
)

type loginForm struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func (f *loginForm) Rules() validation.Rules {
	return validation.For(f, emailRules(&f.Email), rule.Field(&f.Password,
		rule.Required.Message("A senha é obrigatória."), rule.Min(6).Message("A senha deve ter no mínimo 6 caracteres."), rule.Max(100)))
}

type registerForm struct {
	Name         string `json:"name"`
	Email        string `json:"email"`
	Password     string `json:"password"`
	Confirmation string `json:"password_confirmation"`
}

func (f *registerForm) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Name, rule.Required.Message("O nome é obrigatório."),
		rule.Min(3).Message("O nome deve ter no mínimo 3 caracteres."), rule.Max(100)),
		emailRules(&f.Email, rule.Message(model.Unique[models.User](), "Este e-mail já está em uso.")),
		rule.Field(&f.Password, rule.Required.Message("A senha é obrigatória."),
			rule.Min(8).Message("A senha deve ter no mínimo 8 caracteres."), rule.Max(100).Message("A senha deve ter no máximo 100 caracteres."),
			rule.Same(&f.Confirmation).Message("As senhas não conferem.")))
}

func emailRules(email *string, extra ...validation.Rule) validation.FieldRules {
	return rule.Field(email, append([]validation.Rule{rule.Required.Message("O e-mail é obrigatório."),
		rule.Email.Message("Informe um e-mail válido."), rule.Max(255)}, extra...)...)
}

func Login(r *web.Request) *web.Response {
	form, err := r.Validate[loginForm]()
	if err != nil {
		return web.Fail(err)
	}
	auth, err := services.From(r).Auth.Login(r, form.Email, form.Password)
	if err != nil {
		return web.Fail(err)
	}
	if auth == nil {
		return message(http.StatusUnauthorized, "Credenciais inválidas.")
	}
	return success("Login realizado com sucesso.", auth)
}

func Register(r *web.Request) *web.Response {
	form, err := r.Validate[registerForm]()
	if err != nil {
		return web.Fail(err)
	}
	auth, err := services.From(r).Auth.Register(r, form.Name, form.Email, form.Password)
	if err != nil {
		return web.Fail(err)
	}
	return success("Usuário criado com sucesso.", auth).WithStatus(http.StatusCreated)
}

func Logout(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	if user == nil {
		return message(http.StatusUnauthorized, "Unauthenticated.")
	}
	if err := services.From(r).Auth.Logout(r, *user); err != nil {
		return web.Fail(err)
	}
	return message(http.StatusOK, "Logout realizado com sucesso.")
}
