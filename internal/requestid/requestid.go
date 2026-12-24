// Package requestid carries the ID that connects a request with its log lines, its events and its jobs.
package requestid

import "context"

type key struct{}

// With returns a ctx with the ID. An empty ID changes nothing.
func With(ctx context.Context, id string) context.Context {
	if id == "" {
		return ctx
	}
	return context.WithValue(ctx, key{}, id)
}

// From returns an empty string when ctx has no ID.
func From(ctx context.Context) string {
	id, _ := ctx.Value(key{}).(string)
	return id
}
