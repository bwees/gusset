package main

import "github.com/bwees/gusset/web"

// NoteController connects routes to the service.
type NoteController struct{ notes *NoteService }

func NewNoteController(notes *NoteService) *NoteController { return &NoteController{notes} }

func (c *NoteController) RegisterRoutes(r *web.Router) {
	r.Post("/notes", c.notes.Create, web.Route{Access: web.Public()})
	r.Get("/notes/{id}", c.notes.Get, web.Route{Access: web.Public()})
}
