// Package app lists all components of the application.
package app

import (
	"github.com/bwees/gusset"
	"github.com/bwees/gusset/example/todo/config"
	"github.com/bwees/gusset/example/todo/controllers"
	"github.com/bwees/gusset/example/todo/database"
	"github.com/bwees/gusset/example/todo/middleware"
	"github.com/bwees/gusset/example/todo/providers"
	"github.com/bwees/gusset/example/todo/repositories"
	"github.com/bwees/gusset/example/todo/schema"
	"github.com/bwees/gusset/example/todo/services"
	"github.com/bwees/gusset/river"
	"github.com/bwees/gusset/session"
	"github.com/bwees/gusset/web"
)

// The layers of this application. gusset has no opinion about their names.
const (
	Controller gusset.Layer = "controller"
	Middleware gusset.Layer = "middleware"
	Service    gusset.Layer = "service"
	Provider   gusset.Layer = "provider"
	Repository gusset.Layer = "repository"
	Tables     gusset.Layer = "tables"
	Database   gusset.Layer = "database"
)

func New(c config.Config) gusset.App {
	return gusset.App{
		Modules: []gusset.Module{todo, web.Module(c.Web), river.Module(river.SQLite), session.Module[schema.Session](c.Session)},
		Rules: gusset.Rules{
			Controller: {Service, Provider},
			Middleware: {Service, Provider},
			Service:    {Repository, Provider, Database},
			Provider:   {Repository, Provider},
			Repository: {Repository, Tables},
			Tables:     {Database},
		},
	}
}

var todo = gusset.Module{
	Name: "todo",
	Layers: gusset.Layers{
		Controller: {
			controllers.NewProjectController,
			controllers.NewTaskController,
			controllers.NewNotificationController,
			controllers.NewAuthController,
			controllers.NewAdminController,
			controllers.NewLiveController,
			controllers.NewWebController,
		},
		Middleware: {middleware.NewSignIn},
		Service: {
			services.NewProjectService,
			services.NewTaskService,
			services.NewNotificationService,
			services.NewAuthService,
		},
		Provider: {providers.NewProjectAccess},
		Repository: {
			repositories.NewUserRepository,
			repositories.NewSessionRepository,
			repositories.NewProjectRepository,
			repositories.NewProjectMemberRepository,
			repositories.NewTaskRepository,
			repositories.NewAttachmentRepository,
			repositories.NewNotificationRepository,
			repositories.NewMailClient,
		},
		Tables:   {database.New},
		Database: {database.Open},
	},
}
