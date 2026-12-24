package services_test

import (
	"strings"
	"testing"
	"time"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/example/todo/controllers"
	"github.com/bwees/gusset/example/todo/schema"
	"github.com/bwees/gusset/example/todo/services"
	"github.com/bwees/gusset/example/todo/todotest"
)

const password = "correct horse"

func TestSignInWithAPassword(t *testing.T) {
	a := todotest.New(t)
	browser := a.Visitor()
	browser.Post[schema.User]("/auth/admin-sign-up", services.SignUp{Name: "Ann", Email: "ann@example.com", Password: password})
	browser.Fails("unauthorized", "GET", "/projects", nil)

	browser.Post[controllers.LoginResponse]("/auth/login", services.Login{Email: "ann@example.com", Password: password})
	browser.Get[[]schema.Project]("/projects", nil) // the browser has the cookie

	a.Advance(91 * 24 * time.Hour)
	browser.Fails("unauthorized", "GET", "/projects", nil)
}

func TestTooManyWrongPasswords(t *testing.T) {
	a := todotest.New(t)
	eve, wrong := a.Visitor(), services.Login{Email: "ann@example.com", Password: "a wrong password"}
	for range 5 {
		eve.Fails("wrong_credentials", "POST", "/auth/login", wrong)
	}
	eve.Fails("too_many_requests", "POST", "/auth/login", wrong)
	a.Visitor().Fails("wrong_credentials", "POST", "/auth/login", wrong) // a different address

	a.Advance(time.Minute)
	eve.Fails("wrong_credentials", "POST", "/auth/login", wrong)
}

func TestResetPassword(t *testing.T) {
	a := todotest.New(t)
	ann := a.User(schema.User{})
	device := a.As(ann)
	screen := device.Live()

	out, err := a.Command("reset-password", ann.Email)
	if err != nil {
		t.Fatal(err)
	}
	device.Fails("unauthorized", "GET", "/projects", nil)
	if !screen.Closed() {
		t.Error("the live connection is still open")
	}
	_, newPassword, _ := strings.Cut(out, " is ")
	a.Visitor().Post[controllers.LoginResponse]("/auth/login", services.Login{Email: ann.Email, Password: newPassword})

	if _, err := a.Command("reset-password", "eve@example.com"); err == nil {
		t.Error("a user without an account got a password")
	}
}

func TestChangeThePassword(t *testing.T) {
	a := todotest.New(t)
	browser := a.Visitor()
	browser.Post[schema.User]("/auth/admin-sign-up", services.SignUp{Name: "Ann", Email: "ann@example.com", Password: password})
	browser.Post[controllers.LoginResponse]("/auth/login", services.Login{Email: "ann@example.com", Password: password})

	browser.Fails("wrong_credentials", "POST", "/auth/password", services.ChangePassword{Current: "a wrong one", New: "battery staple"})
	same := browser.Fails("invalid", "POST", "/auth/password", services.ChangePassword{Current: password, New: password})
	if len(same.Errors) != 1 || same.Errors[0].Field != "new" {
		t.Errorf("wrong fields: %v", same.Errors)
	}
	browser.Post[gusset.None]("/auth/password", services.ChangePassword{Current: password, New: "battery staple"})
	browser.Fails("unauthorized", "GET", "/projects", nil) // the session ended
	browser.Post[controllers.LoginResponse]("/auth/login", services.Login{Email: "ann@example.com", Password: "battery staple"})
}
