package services

import (
	"context"
	"fmt"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/example/todo/events"
	"github.com/bwees/gusset/example/todo/repositories"
	"github.com/bwees/gusset/example/todo/schema"
)

type NotificationService struct {
	events        *gusset.Events
	projects      *repositories.ProjectRepository
	notifications *repositories.NotificationRepository
}

func NewNotificationService(events *gusset.Events, projects *repositories.ProjectRepository, notifications *repositories.NotificationRepository) *NotificationService {
	return &NotificationService{events: events, projects: projects, notifications: notifications}
}

// Page is one part of a long list. A client sends Next as the cursor of its next request, until Next is empty.
type Page[T any] struct {
	Items []T    `json:"items"`
	Next  string `json:"next"`
}

type ListNotifications struct {
	Limit  int    `query:"limit" default:"100" minimum:"1" maximum:"1000"`
	Cursor string `query:"cursor"`
	User   CurrentUser
}

func (s *NotificationService) List(ctx context.Context, in ListNotifications) (Page[*schema.Notification], error) {
	items, next, err := s.notifications.After(ctx, in.User.ID, in.Cursor, in.Limit)
	return Page[*schema.Notification]{Items: items, Next: next}, err
}

func (s *NotificationService) RegisterHandlers(h *gusset.Handlers) { h.Event(s.projectShared) }

func (s *NotificationService) projectShared(ctx context.Context, e events.ProjectShared) error {
	project, err := s.projects.Get(ctx, e.ProjectID)
	if err != nil {
		return err
	}
	text := fmt.Sprintf("%s shared the project %q with you", e.SharedBy, project.Name)
	if err := s.notifications.Create(ctx, &schema.Notification{UserID: e.UserID, Text: text}); err != nil {
		return err
	}
	return s.events.Publish(ctx, events.NotificationCreated{UserID: e.UserID, Text: text})
}
