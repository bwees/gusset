// Package events has the types of events and jobs. It is below the services, because the sender and the handler need them.
package events

import "github.com/bwees/gusset/example/todo/schema"

type ProjectShared struct {
	ProjectID schema.ProjectID `json:"projectId"`
	UserID    schema.UserID    `json:"userId"`
	SharedBy  string           `json:"sharedBy"`
}

type NotificationCreated struct {
	UserID schema.UserID `json:"userId"`
	Text   string        `json:"text"`
}

// MailAssignee is a job: tell a user about a new task.
type MailAssignee struct {
	TaskID schema.TaskID `json:"taskId"`
}

// SessionEnded closes the live connections of a device.
type SessionEnded struct {
	SessionID schema.SessionID `json:"sessionId"`
}

// MailDueTask is a job: remind a user of a task that is due today.
type MailDueTask struct {
	TaskID schema.TaskID `json:"taskId"`
}
