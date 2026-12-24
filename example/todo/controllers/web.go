package controllers

import (
	"embed"
	"io/fs"

	"github.com/bwees/gusset/web"
)

//go:embed all:build
var build embed.FS

// WebController sends the files of the web application.
type WebController struct{}

func NewWebController() *WebController { return &WebController{} }

func (c *WebController) RegisterRoutes(r *web.Router) {
	files, _ := fs.Sub(build, "build")
	r.WebApp(files)
}
