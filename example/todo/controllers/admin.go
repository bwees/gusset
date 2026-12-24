package controllers

import (
	"github.com/bwees/gusset"
	"github.com/bwees/gusset/example/todo/services"
)

// AdminController has the commands for the person who operates the application.
type AdminController struct{ auth *services.AuthService }

func NewAdminController(auth *services.AuthService) *AdminController {
	return &AdminController{auth: auth}
}

func (c *AdminController) RegisterCommands(cmd *gusset.Commands) {
	cmd.Add("reset-password", "Set a new password for a user", c.auth.ResetPassword)
}
