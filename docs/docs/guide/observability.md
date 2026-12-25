---
title: Logs, metrics and health
description: What an application shows about itself, and how you add your own log lines and metrics.
---

# Logs, metrics and health

gusset writes logs, serves metrics for Prometheus and answers health checks. You write no code for this.

## Write a log line

Use `slog` from the standard library, and give it `ctx`:

```go
slog.InfoContext(ctx, "project shared", "project", project.ID, "user", in.UserID)
```

```
22:41:07 INFO  project shared project=0192f0c1-… user=0192f0c4-… request_id=0192f0d9-…
```

gusset adds the **request ID** to each line with `ctx`. The response has the same ID in the header `X-Request-Id`, and an error has it in the field `requestId`. A user can send it to you, and you find all lines of this request. A job or an event keeps the ID of the request that made it, so you also find the log lines of a job.

`gusset.RequestID(ctx)` returns the ID, for example to send it to a different server.

`LOG_LEVEL` selects the lines, and `LOG_FORMAT=json` changes the form. See [all variables](../reference/variables-and-commands.md#variables).

### Know the lines of gusset

- **`error`:** a request with status 500, with the error. A panic also has the stack. Also a handler that gave up.
- **`warn`:** a handler that failed and will run again, a refused permission, a [proxy that is not in the list](../operate/proxy.md), and jobs in memory that a stop loses.
- **`info`:** the start and the stop, with the version and the address. Also a request whose error has [text that the client does not see](errors.md#all-other-errors).
- **`debug`:** each request and each job.

A response with a status from 400 to 499 is not an `error`, because the client made the mistake.

A `gusset.Secret` shows `[hidden]`. gusset never writes a request body, a cookie or the header `Authorization`.

The line of a request has the pattern of the route, such as `route=/api/projects/{id}`, and never the real path. A path can contain a secret, such as the token of a link. If no route has the path, the line has neither.

## Collect metrics

Metrics are off until you give them an address:

```sh
METRICS_ADDRESS=:9090
```

Prometheus then reads `http://<server>:9090/metrics`. The port is separate, so that a proxy does not publish the metrics to the internet.

| Metric                                 | Labels                                                           | What it shows                                                                  |
| -------------------------------------- | ---------------------------------------------------------------- | ------------------------------------------------------------------------------ |
| `http_server_request_duration_seconds` | `http_request_method`, `http_route`, `http_response_status_code` | Time and number of requests                                                    |
| `gusset_job_duration_seconds`          | `handler`, `result`                                              | Time and number of attempts. The result is `done`, `failed` or `gave_up`.      |
| `gusset_jobs_waiting`                  | `handler`                                                        | Jobs that wait now                                                             |
| `gusset_jobs_oldest_seconds`           | `handler`                                                        | How long the oldest one waits. Use this for an alert.                          |
| `gusset_live_connections`              |                                                                  | Browsers that are connected now                                                |
| `gusset_live_slow_clients_total`       |                                                                  | Connections for live events that gusset closed because the client was too slow |
| `go_...`, `process_...`                |                                                                  | Memory, goroutines, CPU time                                                   |

The label `http_route` is the pattern, such as `/api/projects/{id}`, and never the real path. An unknown path gets `none`. So a scanner that asks for random paths does not make new series. The requests of live events are not in the request metric, because they can be open for hours.

`gusset_jobs_waiting` and `gusset_jobs_oldest_seconds` read the storage of the jobs when Prometheus asks. With many processes on Postgres, each process shows the same value. Use `max`, not `sum`.

### Add your own metric

A component asks for `*prometheus.Registry`. It always exists, also when `METRICS_ADDRESS` is not set:

```go source="app_test.go"
func NewMailClient(registry *prometheus.Registry) *MailClient {
	sent := prometheus.NewCounter(prometheus.CounterOpts{Name: "todo_mails_sent_total", Help: "Mails sent."})
	registry.MustRegister(sent)
	return &MailClient{sent: sent}
}
```

For the state of your database connections, register `collectors.NewDBStatsCollector(db, "todo")` in the same way.

:::warning
Do not use an ID as a label. Each value makes a new series, and Prometheus becomes slow.
:::

Each application has its own registry. The global registry does not work, because a test process starts more than one application.

## Check the health

Two addresses answer health checks:

- **`/livez`** says if the process works. It answers 200 while the process can answer.
- **`/readyz`** says if the process can get requests. It answers 200 after the startup is complete, and 503 before that and during the shutdown.

`/readyz` does not check the database, and this has a reason. When the database fails, all processes fail the check at the same time. Kubernetes then removes all of them, and each user gets an error from the proxy. Without the check, the application answers with a clear error, and it works again when the database works.

[Deploy](../operate/deploy.md#check-the-health) shows the check for Docker.

## Next

- [Deploy](../operate/deploy.md): shutdown and health checks.
- [Errors](errors.md): what goes to the client, and what goes to the log.
