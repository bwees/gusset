---
title: Behind a proxy
description: Settings for a server behind a reverse proxy.
---

# Behind a proxy

If your server is behind a reverse proxy, tell gusset the address of the proxy:

```sh
WEB_TRUSTED_PROXIES=172.18.0.0/16
```

gusset then uses the headers `X-Forwarded-For`, `X-Forwarded-Proto`, `X-Forwarded-Host` and `X-Request-Id` of this proxy. It ignores them from all other addresses, because a client can write each value in them. `localhost` is always trusted.

If a proxy that is not in the list sends `X-Forwarded-Proto`, gusset writes this line one time:

```
WARN  X-Forwarded-Proto from 172.18.0.2 is ignored. If this is your proxy, set WEB_TRUSTED_PROXIES
```

:::warning
If the proxy is not in the list, all users have the address of the proxy. One user can then use the [rate limit](../guide/routes.md#limit-the-requests) of all users.
:::

In your own middleware, `r.RemoteAddr` is now the address of the client, `r.URL.Scheme` is `https` or `http`, and `r.Host` is the public host. A handler gets the first two from a field [`Client web.Client`](../guide/middleware.md#add-an-input-type).

## If gusset refuses your own site

Some proxies change the `Host` header. gusset then cannot see that the page and the API have the same origin, and can refuse a change with the code `cross_origin`. Do one of these:

- Let the proxy keep `Host`.
- Let the proxy send the public host in `X-Forwarded-Host`, and add the proxy to `WEB_TRUSTED_PROXIES`. Some proxies always send it.
- Add the public address: `WEB_ORIGINS=https://todo.example.com`.

You possibly do not see this problem in your own browser. A current browser says over HTTPS that the page and the API are one site. Over HTTP, and in an old browser, gusset can only compare the hosts.

:::warning
If your proxy does not set `X-Forwarded-Host`, make it remove this header. If you do not, a client can write each value in it.
:::

## Make a link for a mail

A link in a mail needs the public address of your application. Read it from a variable of your own, and never from the request:

```go
PublicURL url.URL `env:"PUBLIC_URL,required"`
```

```go
link := c.PublicURL.JoinPath("invitations", token).String()
```

:::warning
An attacker can ask for a new password of Ann, and send `Host: evil.example` with the request. If the link comes from `r.Host`, Ann gets a real mail with a link to the attacker.
:::

## Force HTTPS

gusset does not set the header `Strict-Transport-Security`, because a home network can have no HTTPS. Set it in the proxy.

## Limit the complete server

gusset limits [each client address](../guide/routes.md#limit-the-requests). It has no limit for the complete server. Set this limit in the proxy.

## Next

- [Environment variables of the web server](../reference/web.md#environment-variables).
- [Deploy](deploy.md): health checks and the shutdown.
