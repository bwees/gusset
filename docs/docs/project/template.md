---
title: Start from the template
description: What a new project gets from the template bwees/stack, and which files you change.
---

# Start from the template

The template [`bwees/stack`](https://github.com/bwees/stack) is a complete project with a small application for notes: a server, a web application, tests, CI and a Docker image. Make a project from it with **Use this template** on GitHub. You need [mise](https://mise.jdx.dev), which installs all other tools. Then start all parts:

```sh
mise install
mise run install:web
mise run dev
```

The template has only files that you will change. All other code is in gusset, so a new version of gusset improves each project.

The template has no sign-in, no background work and no live events. Copy these parts from the folder [`example/todo`](https://github.com/bwees/gusset/tree/main/example/todo) of gusset when you need them.

## Know the folders

```
server/
  main.go               the list of all components, and the rules
  main_test.go          tests that call the routes
  internal/
    config/             the variables
    controllers/        routes, and the web application
    services/           the rules of the application
    repositories/       queries
    dtos/               types of the input
    database/           Open, Migrate, a first row, and the migration files
      models/           types of the rows
  tools/schema/main.go  writes and checks the migrations
  openapi.json          generated
web/                    SvelteKit, shadcn-svelte, Tailwind
  src/lib/sdk/client.ts generated from openapi.json
  src/lib/sdk/index.ts  settings of the client, and the text of an error
docs/websockets.md      how to add live events
mise.toml  Dockerfile  .goreleaser.yaml  .github/
```

[Components and layers](../guide/application.md) explains the layers of the server.

## Run the tasks

| Task                     | What it does                                                                                   |
| ------------------------ | ---------------------------------------------------------------------------------------------- |
| `mise run dev`           | Starts the server and the web application, with reload and with a first note                   |
| `mise run schema <name>` | Writes a migration after a change of a model                                                   |
| `mise run openapi`       | Writes `openapi.json` and `client.ts`                                                          |
| `mise run test`          | Go tests                                                                                       |
| `mise run lint`          | `go vet`, a check that each change of a model has a migration, and the linters of the web code |
| `mise run check`         | Checks the types of the web application                                                        |
| `mise run build`         | Builds the server and the web application                                                      |

## Call the API from the browser

[`oazapfts`](https://github.com/oazapfts/oazapfts) writes a function for each route from the OpenAPI document of the server. The `ID` in the route is the name of the function:

```ts
import { getNote } from "$lib/sdk";

const note = await getNote(id);
```

An error status throws an error. Its field `data` is the [problem JSON](../guide/errors.md), with `code` and `requestId`. The function `apiErrorMessage` in `index.ts` makes a text for the user from it.

In development, Vite sends `/api` to the Go server. The browser thus has one origin, as in production.

## Change the database

The template uses SQLite, and `skudra-go/ant` for queries and migrations.

- **From SQLite to Postgres:** use a different driver in `database.Open`, the dialect of Postgres in `database.New` and `tools/schema`, and new migration files. The tests then need a Postgres server.
- **To a different library for queries:** write `database/` and `repositories/` again, and replace `tools/schema` and its two uses in `mise.toml`. Keep the structs in `models/`, and remove the parts of `ant` from them. The services, the controllers and the tests then stay the same.

## Release

A pull request runs the lint, the type check, the tests and the build. It also makes `openapi.json` and `client.ts` again, and fails if they are not current.

release-please makes the version. In a new project, first permit GitHub Actions to create pull requests: **Settings › Actions › General**. GoReleaser then builds the binaries and one image for amd64 and arm64. The image uses Alpine Linux, a user without rights and the volume `/data`. The web application is a folder in the image, and the variable `WEB_STATIC_PATH` has its path. The `HEALTHCHECK` calls the command [`health`](../operate/deploy.md#check-the-health).

## Keep a project current

A project is a copy. No tool merges later changes of the template into it, because each project changes the same files. Most code is in gusset, so update gusset and read [Upgrade](upgrade.md).

## Next

- [Components and layers](../guide/application.md): the rules in `main.go`.
- [Test your application](../guide/testing.md): write more tests.
