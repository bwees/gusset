---
title: OpenAPI and clients
description: Get the OpenAPI document, make a client from it, and change the API safely.
---

# OpenAPI and clients

gusset makes an OpenAPI document from your routes and structs. Get it from the running server, or from the binary without a server:

```sh
curl localhost:8080/api/openapi.json
todo openapi
```

A tool can make a client from this document. The [template](../project/template.md) has a TypeScript client.

Everybody can read the document. Do not put a secret in a description.

## Names in the client

`ProjectService.Create` becomes the function `projectCreate` in the client. The name comes from the service and its method.

:::warning
If you rename the Go method, the function in the client also gets a new name. To keep the old name, set `ID: "projectCreate"` in the route options.
:::

## Describe a route and a field

`Summary` in the route options is the text of a route, and `Deprecated` marks an old one. The tag `doc:"..."` is the text of a field.

gusset fills all other parts. The reference shows [where each part comes from](../reference/web.md#openapi-document).

## Change the API

The API has no version in its path. An old mobile application continues to work if you follow these rules:

- Add a field to an output, or an optional field to an input.
- For a different behavior, add a new route, and mark the old route as deprecated.
- Do not remove a value from a fixed list.
- Do not make an optional field required.

## Next

- [Web application](web-application.md): use the API from a browser.
- [Live events](live-events.md#use-the-types): types for events in the same document.
