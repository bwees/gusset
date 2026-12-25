package controllers

import (
	"github.com/bwees/gusset/example/todo/events"
	"github.com/bwees/gusset/example/todo/schema"
	"github.com/bwees/gusset/example/todo/services"
	"github.com/bwees/gusset/session"
	"github.com/bwees/gusset/web"
)

// LiveController is the list of everything that goes to browsers.
type LiveController struct{}

func NewLiveController() *LiveController { return &LiveController{} }

func (c *LiveController) RegisterRoutes(r *web.Router) {
	l := r.Live("/live", web.LiveRoute{Access: web.SignedIn()})
	l.Connect(func(user services.CurrentUser) []web.Room {
		return []web.Room{web.Room(user.ID.String()), web.Room(user.Session.ID.String())}
	})
	l.Send(func(e events.NotificationCreated) ([]web.Room, events.NotificationCreated) {
		return []web.Room{web.Room(e.UserID.String())}, e
	})
	l.Disconnect(func(e session.Ended[schema.Session]) []web.Room { return []web.Room{web.Room(e.Session.ID.String())} })
}
