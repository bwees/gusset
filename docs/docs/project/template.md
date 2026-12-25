---
title: Start from the template
description: What a new project gets from the template bwees/stack, and which files you change.
---

# Start from the template

:::warning The template is not ready
`bwees/stack` does not use gusset yet. This page describes its next version. Until then, start with the [first application](../guide/getting-started.md), and copy what you need from the folder `example/todo` of gusset.
:::

The template `bwees/stack` is a complete project with the todo application, a web application, tests, CI and a Docker image. Make a project from it, and start all parts with one command:

```sh
mise run dev
```

The template has only files that you will change. All other code is in gusset, so a new version of gusset improves each project.

## Know the folders

```
server/
  main.go               gusset.Main(app.New)
  app/  config/  controllers/  middleware/  services/
  providers/  repositories/  events/  permission/
  database/             Open, Migrate, and the migration files
  schema/               types of the rows
  tools/schema/main.go  writes a new migration
  todotest/             fakes and rows for tests
  openapi.json          generated
web/                    SvelteKit, shadcn-svelte, Tailwind
  src/lib/api/client.ts openapi-fetch
  src/lib/api/schema.ts generated from openapi.json
  src/lib/api/live.ts   Socket.IO client with types
AGENTS.md               for AI agents
mise.toml  Dockerfile  .goreleaser.yaml  .github/  renovate.json
```

[Components and layers](../guide/application.md) explains the folders of the server.

## Run the tasks

| Task                     | What it does                                                                           |
| ------------------------ | -------------------------------------------------------------------------------------- |
| `mise run dev`           | Starts the server and the web application, with reload and with data                   |
| `mise run schema <name>` | Writes a migration after a change of a table                                           |
| `mise run openapi`       | Writes `openapi.json` and `schema.ts`                                                  |
| `mise run test`          | Go tests, and the tests of the web application                                         |
| `mise run check`         | Formats, types, `go vet`, the linter, and a check that all generated files are current |
| `mise run build`         | One binary with the web application                                                    |

## Call the API from the browser

The web application has a typed client. Its types come from the OpenAPI document of the server:

```ts title="web/src/lib/api/client.ts"
import createClient from "openapi-fetch";
import type { paths } from "./schema";

export const api = createClient<paths>({ baseUrl: "/" });
```

```ts
const { data, error } = await api.GET("/api/projects/{id}", { params: { path: { id } } });
```

`error` has the type of the problem JSON, with `code` and `requestId`. The second file, `live.ts`, connects to the server and loads all data again after each `connect`. See [Live events](../guide/live-events.md).

In development, Vite sends `/api` to the Go server. The browser thus has one origin, as in production.

These files are in the template and not in a package, because each project changes them.

## Change the database

The template has one complete choice, so that a new project works at once. It uses SQLite with `river.Module(river.SQLite)`, and `skudra-go/ant` for queries and migrations. A schedule makes a backup of the database each night. To change it, change only `database/`, `repositories/` and `todotest/`.

- **From SQLite to Postgres:** use a different driver in `database.Open`, `river.Module(river.Postgres)`, and new migration files.
- **To a different library for queries:** write the repositories again. The services, the controllers and the tests of routes stay the same.

## Release

A pull request runs `mise run check` and `mise run test`, with a Postgres server if the project uses it.

release-please makes the version. GoReleaser then builds the binaries and one image for amd64 and arm64. The Go binary contains the web application, so the image has one file. It uses `distroless/static`, a user without rights and the volume `/data`. Its `HEALTHCHECK` calls the command `health`.

## Keep a project current

A project is a copy. No tool merges later changes of the template into it, because each project changes the same files. Two things keep it current:

- Renovate updates gusset, all other packages and the tools. Most code is in gusset.
- The page [Upgrade](upgrade.md) also lists the changes of the template that are useful for old projects.

## Next

- [Components and layers](../guide/application.md): the rules in `app/app.go`.
- [Agent guide](agent-guide.md): what `AGENTS.md` tells an AI agent.
