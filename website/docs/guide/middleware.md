---
title: Middleware
description: Run code around each request, and add a type to the inputs.
---

# Middleware

Most applications need no middleware, because the [sign-in](sign-in.md) has its own hook. For a different task, such as a header on each response, add a function around all requests:

```go source="http_test.go"
func (b *Banner) RegisterMiddleware(m *web.Middleware) { m.Use(b.addHeader) }

func (b *Banner) addHeader(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Notice", "The server restarts at 22:00")
		next.ServeHTTP(w, r)
	})
}
```

`addHeader` has the usual type of Go middleware. If you call `Use` more than one time, the first function is the outer one.

Middleware runs [before the sign-in](routes.md#what-happens-before-the-handler), so it does not know the user.

## Add an input type

Some values come from the request, but need more than a tag. An example is the time zone of the user, from a header. Give gusset a function that finds the value:

```go source="http_test.go"
func (z *TimeZones) RegisterInputs(in *web.Inputs) { in.Resolve(z.fromHeader) }

func (z *TimeZones) fromHeader(ctx context.Context, r *http.Request) (TimeZone, error) {
	zone, err := time.LoadLocation(cmp.Or(r.Header.Get("X-Time-Zone"), "UTC"))
	if err != nil {
		return TimeZone{}, apperr.Invalid("the time zone is not known")
	}
	return TimeZone{zone}, nil
}
```

Each input can now have a field of the type `TimeZone`, without a tag:

```go source="http_test.go"
type Today struct{ Zone TimeZone }
```

If the function returns an error, the handler does not run. `CurrentUser` works in the same way.

One such type is always there: `Client web.Client`. It has the address and the user agent of the client, and says if the connection uses HTTPS.

## Next

- [Interfaces](../reference/interfaces.md): all methods that gusset finds in a component.
