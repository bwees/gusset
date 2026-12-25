---
title: Web application
description: Send a single page application from the same binary, or from a different origin.
---

# Web application

A browser application can come from the gusset server or from a different server. The first way needs no settings for cookies or CORS.

## Send it from the same server

Put the built files into the binary, and give them to `WebApp`:

```go title="controllers/web.go"
//go:embed all:build
var build embed.FS
// ...
func (c *WebController) RegisterRoutes(r *web.Router) {
	files, _ := fs.Sub(build, "build")
	r.WebApp(files)
}
```

gusset reads the files at the start of the server. If `index.html` is missing, the server stops. A [command](commands.md) does not need the files.

If a path is a file, the client gets the file. Each other path gets `index.html`, so that the router in the browser can show the page:

| Request                                                  | Header `Accept`     | Response     |
| -------------------------------------------------------- | ------------------- | ------------ |
| A browser opens `/projects/7`                            | `text/html,…`       | `index.html` |
| `curl`, a health check or a link preview asks for `/`    | `*/*`, or no header | `index.html` |
| A program asks for `/projects/7`                         | `application/json`  | 404          |
| An old page asks for `/app/old.js`, which does not exist | `*/*`               | 404          |

A path with an extension, such as `.js`, is the path of a file. If the file does not exist, only a client that names `text/html` gets `index.html`. An old page thus never gets HTML as a script.

A path below `/api` never gets HTML. An unknown path there is an error with the code `route_not_found`.

Files with a hash in the name, in a folder `immutable`, stay in the browser cache for one year. The browser checks all other files each time. If your build made `.br` and `.gz` files, gusset sends them.

:::warning
Everybody can read these files. Do not put a secret in them.
:::

## Use a different origin

An **origin** is the scheme, the host and the port of a page, such as `https://app.example.com`. By default, only pages from the origin of the server can use the API. This stops a page on another site that sends a request with the cookie of your user.

If your web application is on a different origin, permit it:

```sh
WEB_ORIGINS=https://app.example.com,http://localhost:5173
```

gusset then sends the CORS headers (cross-origin resource sharing). Pages of these origins can use all routes and [live events](live-events.md), with the cookies of the user. Add only sites that you control. A pattern such as `https://*.example.com` stops the startup.

For a public API, permit all sites with `WEB_ORIGINS=*`. Their pages can use a token, but no cookie: gusset refuses a change that has one.

:::warning
If a proxy signs the users in and sends a header with the user, do not use `*`. gusset does not see the cookie of the proxy, so a page of each site can act as the user.
:::

A browser sends the cookies with each WebSocket. If your application sets a cookie for the complete domain, such as `.example.com`, list the origins, because `*` then refuses the live events of `app.example.com`.

With a list of origins, tell `fetch` in the browser to send the cookie. With `*`, do not set `credentials`:

```ts
await fetch("https://api.example.com/api/projects", { credentials: "include" });
```

For [live events](live-events.md), set `withCredentials: true` in the Socket.IO client.

An image from the API needs `<img crossorigin="use-credentials">`.

:::warning
The cookie works only if both sites are below one domain, such as `app.example.com` and `api.example.com`. This is the effect of `SameSite=Lax`. For a page on a different domain, use a token in the `Authorization` header.
:::

The page can read the headers `X-Request-Id`, `Retry-After` and `Content-Disposition`, also when the response is an error.

### What gusset refuses

A page of an origin that is not in the list cannot send a `POST`, `PUT`, `PATCH` or `DELETE`. It gets a 403 with the code `cross_origin`. The same applies to a WebSocket.

The page can send a `GET`, but the browser does not show it the response. Your handler still runs. So a `GET` must never change data.

The page also cannot use live events.

A program without a browser, such as a mobile application, has no origin. It always works.

## Next

- [Behind a proxy](../operate/proxy.md): if gusset refuses your own site.
- [Live events](live-events.md): show changes immediately.
