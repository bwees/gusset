---
title: Behind a proxy
description: Settings for a server behind a reverse proxy.
---

# Behind a proxy

If your server is behind a reverse proxy, tell gusset the address of the proxy:

```sh
WEB_TRUSTED_PROXIES=172.18.0.0/16
```

gusset then uses the headers `X-Forwarded-For`, `X-Forwarded-Proto` and `X-Request-Id` of this proxy. It ignores them from all other addresses, because a client can write each value in them. `localhost` is always trusted.

:::warning
If the proxy is not in the list, all users have the address of the proxy. One user can then use the [rate limit](../guide/routes.md#limit-the-requests) of all users.
:::

In your own middleware, `r.RemoteAddr` is now the address of the client, and `r.URL.Scheme` is `https` or `http`. A handler gets both from a field [`Client web.Client`](../guide/middleware.md#add-an-input-type).

## If gusset refuses your own site

Some proxies change the `Host` header. gusset then cannot see that the page and the API have the same origin, and can refuse a change with the code `cross_origin`. Add the public address:

```sh
WEB_ORIGINS=https://todo.example.com
```

## Force HTTPS

gusset does not set the header `Strict-Transport-Security`, because a home network can have no HTTPS. Set it in the proxy.

## Limit the complete server

gusset limits [each client address](../guide/routes.md#limit-the-requests). It has no limit for the complete server. Set this limit in the proxy.

## Next

- [Environment variables of the web server](../reference/web.md#environment-variables).
- [Deploy](deploy.md): health checks and the shutdown.
