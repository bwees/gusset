// Package uploads is between the routes of the package web and the module that keeps the parts of an upload.
package uploads

import (
	"context"
	"net/http"
)

// Route has the methods of the application for one address. item is what the application returned at the start, as JSON.
type Route struct {
	Save   func(ctx context.Context, item []byte, path string) error
	Cancel func(ctx context.Context, item []byte) error
}

// Engine keeps the parts of the uploads.
type Engine interface {
	// Bind comes before each other call. pattern is the address of the route, such as /api/tasks/{id}/files.
	Bind(pattern string, route Route)
	// Create returns the ID of a new upload. An empty file is complete at once.
	Create(ctx context.Context, pattern string, size int64, item []byte) (id string, err error)
	// Serve answers a request for one upload. It writes nothing when it returns an error.
	Serve(w http.ResponseWriter, r *http.Request, pattern, id string) error
}
