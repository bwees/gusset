---
title: Variables and commands
description: The environment variables that gusset reads, the tags of the configuration, and the commands of each binary.
---

# Variables and commands

The guides [Configuration](../guide/configuration.md) and [Commands](../guide/commands.md) explain these parts. This page lists them.

```sh
LOG_FORMAT=json METRICS_ADDRESS=:9090 todo serve
```

## Variables

These variables work in each application. You do not add them to your struct. `gusset.Main` reads them before it builds the application.

| Variable          | Values                                                                                           | Default                                                                 | Guide                                                |
| ----------------- | ------------------------------------------------------------------------------------------------ | ----------------------------------------------------------------------- | ---------------------------------------------------- |
| `LOG_LEVEL`       | `debug`, `info`, `warn`, `error`                                                                 | `info`                                                                  | [Logs](../guide/observability.md#write-a-log-line)   |
| `LOG_FORMAT`      | `console`, `json`                                                                                | `console`                                                               | [Logs](../guide/observability.md#write-a-log-line)   |
| `METRICS_ADDRESS` | An address, such as `:9090`                                                                      | Not set: no metrics                                                     | [Metrics](../guide/observability.md#collect-metrics) |
| `PORT`            | A port, where the web server listens if [`WEB_ADDRESS`](web.md#environment-variables) is not set | `8080`, or the [port of your application](web.md#environment-variables) |                                                      |
| `STOP_DELAY`      | A duration, such as `5s`                                                                         | `0s`                                                                    | [Shut down](../operate/deploy.md#shut-down)          |

An application with `web.Config` also has the [variables of the web server](web.md#environment-variables), and one with `session.Config` has the [time limits of a session](../guide/sessions.md#know-the-time-limits). `uploads.Config` has the [folder for the parts](../guide/uploads.md#add-the-module).

## Tags of the configuration

| Tag                                        | Meaning                                                               |
| ------------------------------------------ | --------------------------------------------------------------------- |
| `env:"HOST"`                               | The name of the variable                                              |
| `env:"HOST,required"`                      | The variable must be set                                              |
| `envDefault:"25"`                          | The default value                                                     |
| `envPrefix:"MAIL_"`                        | The start of all names in a nested struct                             |
| `minimum:"1"`, `maxLength:"20"` and others | A check of the value, as in [the input of a route](web.md#input-tags) |

- Each variable can also come from a file, with the suffix `_FILE`.
- The types are `string`, `bool`, numbers, `time.Duration`, `url.URL`, lists with commas, and each type with `UnmarshalText`.

## Commands

| Command                | What it does                                                                                     | Only with    |
| ---------------------- | ------------------------------------------------------------------------------------------------ | ------------ |
| `todo` or `todo serve` | Runs the application                                                                             |              |
| `todo help`            | Shows all commands                                                                               |              |
| `todo config`          | Shows each variable, its value and its default. Hides secrets, also a password in a URL.         |              |
| `todo migrate`         | Calls [`Migrate`](../guide/database.md#create-and-change-the-tables) of all components and stops |              |
| `todo health`          | Returns 0 if the running application is [ready](../operate/deploy.md#check-the-health)           | `web.Module` |
| `todo openapi`         | Writes the [OpenAPI document](../guide/api-document.md). It needs no database.                   | `web.Module` |

## Input of a command

| Tag                    | Type                      | Meaning                                            |
| ---------------------- | ------------------------- | -------------------------------------------------- |
| `arg:"email"`          | `string`                  | A value by its position. All of them are required. |
| `flag:"keep-sessions"` | `string`, `bool` or `int` | An optional value with a name                      |
| `help:"..."`           |                           | The text of a flag in the help                     |
| `default:"..."`        |                           | The default of a `string` flag                     |

## Startup errors

| Mistake                                                             | Message                                                                                                          |
| ------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------- |
| A variable that is `required` is not set                            | `MAIL_HOST is not set`                                                                                           |
| A value does not have the type of the field                         | `STOP_DELAY="soon" is not a duration, such as 24h or 10m`                                                        |
| A value breaks a check, or is not in `Values`                       | `KEEP_DAYS must be at least 1`                                                                                   |
| A wrong limit for a duration                                        | `config.Backup.Interval: the tag minimum:"soon" is not a duration`                                               |
| A variable and its file are both set                                | `MAIL_PASSWORD and MAIL_PASSWORD_FILE are both set. Remove one`                                                  |
| A field has no `env` tag                                            | `config.Config.Timeout has no env tag. Add one, or make the field unexported`                                    |
| Two fields read the same variable                                   | `MAIL_HOST is in config.Mail.Host and config.Reports.Host. Give one of them a different prefix`                  |
| A field has the name of a [variable of gusset](#variables)          | `config.Config.Level has the variable LOG_LEVEL, which gusset reads itself. Use a different name`                |
| Two nested fields have the same type, and a constructor asks for it | `repositories.Client needs config.Server, but config.Config has 2: Main, Backup. Ask for config.Config`          |
| Two controllers add the same command                                | `command "reset-password" exists two times: controllers.AdminController, controllers.UserController. Rename one` |
| A wrong number of arguments                                         | `reset-password: wrong number of arguments. Want 1, got 0`                                                       |
| A field of a command without a tag                                  | `command "reset-password": services.ResetPassword.Keep needs exactly one of the tags arg and flag`               |
| Unknown command                                                     | `unknown command "reset". Run "todo help"`                                                                       |
