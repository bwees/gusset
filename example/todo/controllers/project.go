package controllers

import (
	"github.com/bwees/gusset/example/todo/permission"
	"github.com/bwees/gusset/example/todo/services"
	"github.com/bwees/gusset/web"
)

type ProjectController struct{ projects *services.ProjectService }

func NewProjectController(projects *services.ProjectService) *ProjectController {
	return &ProjectController{projects: projects}
}

func (c *ProjectController) RegisterRoutes(r *web.Router) {
	r.Get("/projects", c.projects.List, web.Route{Access: web.Needs(permission.ProjectRead)})
	r.Post("/projects", c.projects.Create, web.Route{Access: web.Needs(permission.ProjectWrite)})
	r.Get("/projects/{id}", c.projects.Get, web.Route{Access: web.Needs(permission.ProjectRead)})
	r.Post("/projects/{id}/members", c.projects.Share, web.Route{Access: web.Needs(permission.ProjectWrite)})
}
