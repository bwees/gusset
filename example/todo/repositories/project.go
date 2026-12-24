package repositories

import (
	"context"

	"github.com/bwees/gusset/example/todo/database"
	"github.com/bwees/gusset/example/todo/schema"

	"github.com/skudra-go/ant"
)

type ProjectRepository struct{ db *database.DB }

func NewProjectRepository(db *database.DB) *ProjectRepository { return &ProjectRepository{db: db} }

func (r *ProjectRepository) Get(ctx context.Context, id schema.ProjectID) (*schema.Project, error) {
	project, err := r.db.Tables(ctx).Projects.Find(ctx, id)
	return project, database.Problem(err)
}

func (r *ProjectRepository) Create(ctx context.Context, project *schema.Project) error {
	return database.Problem(r.db.Tables(ctx).Projects.InsertOnly(ctx, project))
}

// Visible are the projects that the user owns or is a member of.
func (r *ProjectRepository) Visible(ctx context.Context, user schema.UserID) ([]*schema.Project, error) {
	member := r.db.Tables(ctx).ProjectMembers.Where(
		ant.EqCol(&schema.ProjectMembers.ProjectID, &schema.Projects.ID),
		ant.Eq(&schema.ProjectMembers.UserID, user),
	)
	return r.db.Tables(ctx).Projects.
		Where(ant.Or(ant.Eq(&schema.Projects.OwnerID, user), ant.Exists(member))).
		OrderBy(&schema.Projects.Name).
		All(ctx)
}

type ProjectMemberRepository struct{ db *database.DB }

func NewProjectMemberRepository(db *database.DB) *ProjectMemberRepository {
	return &ProjectMemberRepository{db: db}
}

func (r *ProjectMemberRepository) Create(ctx context.Context, member *schema.ProjectMember) error {
	return database.Problem(r.db.Tables(ctx).ProjectMembers.InsertOnly(ctx, member))
}

func (r *ProjectMemberRepository) Count(ctx context.Context, project schema.ProjectID) (int64, error) {
	return r.db.Tables(ctx).ProjectMembers.Where(ant.Eq(&schema.ProjectMembers.ProjectID, project)).Count(ctx)
}

func (r *ProjectMemberRepository) Exists(ctx context.Context, project schema.ProjectID, user schema.UserID) (bool, error) {
	return r.db.Tables(ctx).ProjectMembers.Where(
		ant.Eq(&schema.ProjectMembers.ProjectID, project),
		ant.Eq(&schema.ProjectMembers.UserID, user),
	).Exists(ctx)
}
