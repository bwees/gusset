package services

import (
	"context"
	"database/sql"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/apperr"
	"github.com/bwees/gusset/example/todo/events"
	"github.com/bwees/gusset/example/todo/providers"
	"github.com/bwees/gusset/example/todo/repositories"
	"github.com/bwees/gusset/example/todo/schema"
)

const maxMembers = 50

var ErrProjectFull = apperr.New(apperr.KindConflict, "project_full", "the project has the largest number of members")

type ProjectService struct {
	db       *sql.DB
	events   *gusset.Events
	projects *repositories.ProjectRepository
	members  *repositories.ProjectMemberRepository
	users    *repositories.UserRepository
	access   *providers.ProjectAccess
}

func NewProjectService(db *sql.DB, events *gusset.Events, projects *repositories.ProjectRepository, members *repositories.ProjectMemberRepository, users *repositories.UserRepository, access *providers.ProjectAccess) *ProjectService {
	return &ProjectService{db: db, events: events, projects: projects, members: members, users: users, access: access}
}

type ListProjects struct{ User CurrentUser }

type CreateProject struct {
	Name string `json:"name" minLength:"1" maxLength:"200"`
	User CurrentUser
}

type ProjectByID struct {
	ID   schema.ProjectID `path:"id"`
	User CurrentUser
}

type ShareProject struct {
	ID     schema.ProjectID `path:"id"`
	UserID schema.UserID    `json:"userId"`
	User   CurrentUser
}

func (s *ProjectService) List(ctx context.Context, in ListProjects) ([]*schema.Project, error) {
	return s.projects.Visible(ctx, in.User.ID)
}

func (s *ProjectService) Get(ctx context.Context, in ProjectByID) (*schema.Project, error) {
	return s.access.Visible(ctx, in.ID, in.User.ID)
}

func (s *ProjectService) Create(ctx context.Context, in CreateProject) (*schema.Project, error) {
	project := &schema.Project{OwnerID: in.User.ID, Name: in.Name}
	err := s.projects.Create(ctx, project)
	return project, err
}

// Share saves the member and publishes the event in one transaction. NotificationService also writes in it.
func (s *ProjectService) Share(ctx context.Context, in ShareProject) (gusset.None, error) {
	project, err := s.projects.Get(ctx, in.ID)
	if err != nil {
		return gusset.None{}, err
	}
	if project.OwnerID != in.User.ID {
		return gusset.None{}, apperr.Forbidden("only the owner can share the project")
	}
	if _, err := s.users.Get(ctx, in.UserID); err != nil {
		return gusset.None{}, err
	}
	return gusset.None{}, gusset.Tx(ctx, s.db, func(ctx context.Context) error {
		if n, err := s.members.Count(ctx, project.ID); err != nil {
			return err
		} else if n >= maxMembers {
			return ErrProjectFull.With("the project already has %d members", n)
		}
		if err := s.members.Create(ctx, &schema.ProjectMember{ProjectID: project.ID, UserID: in.UserID}); err != nil {
			return err
		}
		return s.events.Publish(ctx, events.ProjectShared{ProjectID: project.ID, UserID: in.UserID, SharedBy: in.User.Name})
	})
}
