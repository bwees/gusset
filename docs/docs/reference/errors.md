---
title: Error codes
description: The stable codes in the problem JSON of gusset.
---

# Error codes

Each error of a route is problem JSON with a `code`. A client compares the `code`, and not the `detail`. [Errors](../guide/errors.md) explains them.

```json
{
  "status": 404,
  "title": "Not Found",
  "code": "not_found",
  "detail": "project not found",
  "requestId": "0197a3b0-6f1e-7c55-a3c1-0242ac120002"
}
```

A code is a stable text in small letters with underscores. gusset does not use a URL as the `type` of an error.

A code in this list never gets a different meaning. A new version of gusset can add codes. A client must thus treat an unknown code as its status.

## From services

The functions of the package `apperr` make these codes.

| Code                | Status | Function                                                                                                   | What the client can do              |
| ------------------- | ------ | ---------------------------------------------------------------------------------------------------------- | ----------------------------------- |
| `invalid`           | 422    | `Invalid`, `InvalidField`                                                                                  | Show `errors` beside the fields     |
| `unauthorized`      | 401    | `Unauthorized`                                                                                             | Go to the sign-in                   |
| `forbidden`         | 403    | `Forbidden`                                                                                                | Show the message                    |
| `not_found`         | 404    | `NotFound`                                                                                                 | Show that it does not exist         |
| `conflict`          | 409    | `Conflict`                                                                                                 | Load the data again                 |
| `gone`              | 410    | `Gone`                                                                                                     | Show that it is no longer available |
| `too_large`         | 413    | `TooLarge`                                                                                                 | Send less, or show the limit        |
| `too_many_requests` | 429    | An `apperr.Error` with `RetryAfter`, or the [rate limit](../guide/routes.md#limit-the-requests) of a route | Wait for the time in `Retry-After`  |
| `unavailable`       | 503    | `Unavailable`                                                                                              | Try again later                     |

gusset does not change an error of the database. Your [repository](../guide/database.md#return-an-error-that-the-client-understands) returns `not_found` for a missing row and `conflict` for a value that must be unique.

## From the web server

| Code                     | Status | Reason                                                                                                                                                                                                          |
| ------------------------ | ------ | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `invalid_json`           | 400    | The body is not valid JSON                                                                                                                                                                                      |
| `permission_missing`     | 403    | The user does not have the permission. `detail` has its name.                                                                                                                                                   |
| `cross_origin`           | 403    | A page of a different site sent a change or opened a WebSocket, and its origin is not in [`WEB_ORIGINS`](../guide/web-application.md#use-a-different-origin). With `*`, only a request with a cookie gets this. |
| `route_not_found`        | 404    | No route has this path                                                                                                                                                                                          |
| `method_not_allowed`     | 405    | The path exists with a different method. The header `Allow` has the list.                                                                                                                                       |
| `body_too_large`         | 413    | The body is larger than the limit                                                                                                                                                                               |
| `unsupported_media_type` | 415    | The `Content-Type` is wrong                                                                                                                                                                                     |
| `internal`               | 500    | An error or a panic. The log has the reason, with the same `requestId`.                                                                                                                                         |
| `timeout`                | 503    | The handler needed more time than its [limit](web.md#limits)                                                                                                                                                    |

## Your own codes

An application adds codes with `apperr.New`. See [Add your own code](../guide/errors.md#add-your-own-code). Do not use a code from this page for a different meaning.
