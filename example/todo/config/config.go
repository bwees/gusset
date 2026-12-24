// Package config is what the operator sets before the start.
package config

import (
	"github.com/bwees/gusset"
	"github.com/bwees/gusset/session"
	"github.com/bwees/gusset/web"
)

type Config struct {
	Web     web.Config     `envPrefix:"WEB_"`
	Session session.Config `envPrefix:"SESSION_"`
	DB      DB             `envPrefix:"DB_"`
	Mail    Mail           `envPrefix:"MAIL_"`
	DataDir string         `env:"DATA_DIR" envDefault:"data"`
	// KeepDays is the time after which a task that is done goes away.
	KeepDays int `env:"KEEP_DAYS" envDefault:"30" minimum:"1"`
}

type DB struct {
	File string `env:"FILE" envDefault:"todo.db"`
}

type Mail struct {
	Host     string        `env:"HOST,required"`
	Port     string        `env:"PORT" envDefault:"25"`
	From     string        `env:"FROM" envDefault:"todo@example.com"`
	User     string        `env:"USER"`
	Password gusset.Secret `env:"PASSWORD"`
}
