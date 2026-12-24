package controllers

import (
	"github.com/bwees/gusset/example/todo/services"
	"github.com/bwees/gusset/web"
)

type NotificationController struct{ notifications *services.NotificationService }

func NewNotificationController(notifications *services.NotificationService) *NotificationController {
	return &NotificationController{notifications: notifications}
}

func (c *NotificationController) RegisterRoutes(r *web.Router) {
	r.Get("/notifications", c.notifications.List, web.Route{Access: web.SignedIn()})
}
