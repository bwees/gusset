---
title: Configuration
description: How an application reads its environment variables into one Go struct.
---

# Configuration

The configuration is one Go struct. Its values come from environment variables:

```go title="config/config.go"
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
	// ...
	Password gusset.Secret `env:"PASSWORD"`
}
```

`env` is the name of the variable, and `envPrefix` is the start of all names in a nested struct. So this application reads `MAIL_HOST` and `MAIL_PASSWORD`. `envDefault` gives a default value. `required` stops the startup if the variable is not set. An empty variable is not set, because a Compose file often has one.

A field can be a `string`, a `bool`, a number, a `time.Duration` or a `url.URL`. It can also be a list with commas, or have each type with `UnmarshalText`. There is no configuration file.

The configuration is only for values that the operator sets before the start, such as the place of the database. If an administrator changes a value while the application runs, keep it in a table of your own.

## Use the values

`gusset.Main` reads the variables and calls your function with the struct:

```go title="main.go"
func main() { gusset.Main(app.New) }
```

A [test](testing.md#change-the-configuration) calls the same function with different values. The application thus has only one description.

A constructor asks for the part that it needs, or for the complete struct:

```go title="repositories/mailer.go"
func NewMailClient(c config.Mail) *MailClient { return &MailClient{config: c} }
```

Use a nested struct also for one variable of an outside system, such as `Chat` with the field `URL`. Only its client then asks for it. The package `config` is below all other packages, so each of them can import it.

## Protect a secret

A `gusset.Secret` shows `[hidden]` in logs, errors and JSON. `Reveal()` returns the value. Call it only where you send the secret.

For Docker secrets, each variable can also come from a file. Add `_FILE` to its name:

```sh
MAIL_PASSWORD_FILE=/run/secrets/mail_password
```

gusset removes the line end of the file.

## Check the values

The [tags that check the input of a route](../reference/web.md#input-tags) also work here. A limit for a `time.Duration` is a duration, such as `minimum:"1s"`. A string type with the method [`Values`](sign-in.md#decide-what-a-user-can-do) permits only these values:

```go
type Backup struct {
	Interval time.Duration `env:"INTERVAL" envDefault:"24h" minimum:"1m"`
	Keep     int           `env:"KEEP" envDefault:"7" minimum:"1"`
	Mode     Mode          `env:"MODE" envDefault:"fast"`
}
```

gusset shows all errors at one time. An error of a tag does not have the value, because it can be a secret:

```
error: the configuration is not correct:
MAIL_HOST is not set
MAIL_PASSWORD and MAIL_PASSWORD_FILE are both set. Remove one
BACKUP_INTERVAL must be at least 1m
BACKUP_MODE must be one of fast, safe
```

gusset does not check an optional variable that is not set.

If a rule compares two values, add the method `Validate`. gusset calls it after it read all values, also on a nested struct:

```go source="app_test.go"
func (c Config) Validate() error {
	if c.MinWorkers > c.MaxWorkers {
		return errors.New("MIN_WORKERS must not be above MAX_WORKERS")
	}
	return nil
}
```

## Show the configuration

The command `todo config` shows each variable, its value and its default. It hides secrets, also a password in a URL.

gusset itself also reads some variables, such as `LOG_LEVEL` and `PORT`. You do not add them to your struct. If your struct has a field with one of these names, the application does not start.

## Next

- [Variables and commands](../reference/variables-and-commands.md): the variables that gusset reads, and the startup errors.
- [Commands](commands.md): add a command to the binary.
