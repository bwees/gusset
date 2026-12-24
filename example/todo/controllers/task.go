package controllers

import (
	"context"

	"github.com/bwees/gusset/example/todo/permission"
	"github.com/bwees/gusset/example/todo/services"
	"github.com/bwees/gusset/web"
)

const maxAttachment = 5 << 30

type TaskController struct{ tasks *services.TaskService }

func NewTaskController(tasks *services.TaskService) *TaskController {
	return &TaskController{tasks: tasks}
}

func (c *TaskController) RegisterRoutes(r *web.Router) {
	r.Get("/projects/{id}/tasks", c.tasks.List, web.Route{Access: web.Needs(permission.TaskRead)})
	r.Post("/projects/{id}/tasks", c.tasks.Create, web.Route{Access: web.Needs(permission.TaskWrite)})
	r.Patch("/tasks/{id}", c.tasks.Update, web.Route{Access: web.Needs(permission.TaskWrite)})
	r.Post("/tasks/{id}/assignee", c.tasks.Assign, web.Route{Access: web.Needs(permission.TaskWrite)})
	r.Post("/tasks/{id}/attachment", c.tasks.Attach, web.Route{
		Access:  web.Needs(permission.TaskWrite),
		MaxBody: maxAttachment,
	})
	r.Get("/tasks/{id}/attachment", c.attachment, web.Route{Access: web.Needs(permission.TaskRead)})
}

func (c *TaskController) attachment(ctx context.Context, in services.TaskByID) (web.File, error) {
	file, err := c.tasks.Attachment(ctx, in)
	return web.File{Name: "attachment", Content: file, Download: true}, err
}
