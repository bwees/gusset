// Package providers has logic that more than one service needs.
package providers

import (
	"context"

	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/example/todo/repositories"
	"github.com/bwees/gusset/example/todo/schema"
)

// ProjectAccess decides who can see an project. ProjectService and TaskService both need it.
type ProjectAccess struct {
	projects *repositories.ProjectRepository
	members  *repositories.ProjectMemberRepository
}

func NewProjectAccess(projects *repositories.ProjectRepository, members *repositories.ProjectMemberRepository) *ProjectAccess {
	return &ProjectAccess{projects: projects, members: members}
}

// Visible returns the project, or NotFound when the user cannot see it.
func (a *ProjectAccess) Visible(ctx context.Context, project schema.ProjectID, user schema.UserID) (*schema.Project, error) {
	found, err := a.projects.Get(ctx, project)
	if err != nil {
		return nil, err
	}
	if found.OwnerID == user {
		return found, nil
	}
	member, err := a.members.Exists(ctx, project, user)
	if err == nil && !member {
		err = apperr.NotFound("project %q not found", project)
	}
	return found, err
}
