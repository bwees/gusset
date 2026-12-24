// Package schema has the tables. A struct is the only description of its table.
package schema

import (
	"time"

	"github.com/bwees/gusset/session"

	"github.com/skudra-go/ant"
)

// Tables is the list of all tables. A repository gets it from database.DB.
type Tables struct {
	ant.Context
	Users          ant.Table[User]
	Projects       ant.Table[Project]
	ProjectMembers ant.Table[ProjectMember]
	Tasks          ant.Table[Task]
	Notifications  ant.Table[Notification]
	Sessions       ant.Table[Session]
}

// A query names a column with a pointer to a field of these variables, such as &schema.Tasks.Title.
var (
	Users          = ant.Fields[User]()
	Projects       = ant.Fields[Project]()
	ProjectMembers = ant.Fields[ProjectMember]()
	Tasks          = ant.Fields[Task]()
	Notifications  = ant.Fields[Notification]()
	Sessions       = ant.Fields[Session]()
)

type (
	UserID         = ID[User]
	ProjectID      = ID[Project]
	TaskID         = ID[Task]
	NotificationID = ID[Notification]
	SessionID      = ID[Session]
)

type User struct {
	Model[User]
	Name         string `json:"name"`
	Email        string `ant:"unique" json:"email"`
	PasswordHash string `json:"-"`
	Role         Role   `json:"role"`
}

type Role string

const (
	RoleAdmin  Role = "admin"
	RoleMember Role = "member"
	RoleGuest  Role = "guest" // can only read
)

func (Role) Values() []Role { return []Role{RoleAdmin, RoleMember, RoleGuest} }

// Session is one device that is signed in.
type Session struct {
	Model[Session]
	UserID UserID
	User   *User
	session.Fields
}

func (Session) Configure(b *ant.ModelBuilder[Session]) {
	b.BelongsTo(&Sessions.User).OnDelete(ant.Cascade)
	b.Index(&Sessions.TokenHash).Unique()
}

type Project struct {
	Model[Project]
	OwnerID UserID `json:"ownerId"`
	Owner   *User  `json:"-"`
	Name    string `json:"name"`
}

func (Project) Configure(b *ant.ModelBuilder[Project]) {
	b.BelongsTo(&Projects.Owner).OnDelete(ant.Cascade)
}

// ProjectMember is a user who can see the project of a different user.
type ProjectMember struct {
	ProjectID ProjectID
	Project   *Project
	UserID    UserID
	User      *User
}

func (ProjectMember) Configure(b *ant.ModelBuilder[ProjectMember]) {
	b.CompositeKey(ant.F(&ProjectMembers.ProjectID), ant.F(&ProjectMembers.UserID))
	b.BelongsTo(&ProjectMembers.Project).OnDelete(ant.Cascade)
	b.BelongsTo(&ProjectMembers.User).OnDelete(ant.Cascade)
}

type Task struct {
	Model[Task]
	ProjectID  ProjectID    `json:"projectId"`
	Project    *Project     `json:"-"`
	Title      string       `json:"title"`
	Labels     List[string] `json:"labels"`
	AssigneeID *UserID      `json:"assigneeId"`
	Assignee   *User        `json:"-"`
	DueAt      *time.Time   `json:"dueAt"`
	DoneAt     *time.Time   `json:"doneAt"`
}

func (Task) Configure(b *ant.ModelBuilder[Task]) {
	b.BelongsTo(&Tasks.Project).OnDelete(ant.Cascade)
	b.BelongsTo(&Tasks.Assignee).OnDelete(ant.SetNull)
	b.Index(&Tasks.DueAt)
}

type Notification struct {
	Model[Notification]
	UserID UserID `json:"userId"`
	User   *User  `json:"-"`
	Text   string `json:"text"`
}

func (Notification) Configure(b *ant.ModelBuilder[Notification]) {
	b.BelongsTo(&Notifications.User).OnDelete(ant.Cascade)
}
