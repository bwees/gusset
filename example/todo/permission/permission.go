// Package permission has the permissions of the routes.
package permission

type Permission string

const (
	Admin Permission = "admin"

	ProjectRead  Permission = "project.read"
	ProjectWrite Permission = "project.write"
	TaskRead     Permission = "task.read"
	TaskWrite    Permission = "task.write"
)

// Values is the list in the OpenAPI document. A route with a permission that is not here stops the startup.
func (Permission) Values() []Permission {
	return []Permission{Admin, ProjectRead, ProjectWrite, TaskRead, TaskWrite}
}
