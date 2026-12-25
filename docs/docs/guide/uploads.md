---
title: Uploads in parts
description: Receive a large file that continues after a lost connection, also through a proxy with a size limit.
---

# Uploads in parts

A normal [upload](input.md#get-an-upload) is one request. This is sufficient for most files. Use an upload in parts if one of these is true:

- A proxy limits the size of a request. For example, Cloudflare permits 100 MB.
- A lost connection must not start a large file again from zero.

The browser sends the file in parts, and asks the server where to continue. gusset uses the protocol [`tus`](https://tus.io), so there are clients for browsers, iOS and Android.

## Add the module

```go source="uploads_test.go"
Modules: []gusset.Module{todo, web.Module(c.Web), uploads.Module(c.Uploads)},
```

```go source="uploads_test.go"
Uploads uploads.Config `envPrefix:"UPLOAD_"`
```

| Variable      | Default        | Meaning                                                                                               |
| ------------- | -------------- | ----------------------------------------------------------------------------------------------------- |
| `UPLOAD_DIR`  | `data/uploads` | The folder for the parts. Put it on the disk of the final files, so that `os.Rename` can move a file. |
| `UPLOAD_KEEP` | `24h`          | gusset removes an upload without a new byte for this time                                             |

## Write the route

`r.Uploads` takes three methods, in the order in which they run. They are usually methods of the service:

```go source="uploads_test.go"
r.Uploads("/tasks/{id}/files", c.files.Start, c.files.Save, nil, web.Route{
	Access:  web.Needs(TaskWrite),
	MaxBody: maxFile,
})
```

`MaxBody` is the limit for the complete file, and is required. The route can also have `RateLimit`, which counts only the start, `Timeout` and `Root`.

### Permit the file

`Start` runs before the first byte. Its input is a normal [input struct](input.md) without a body. The header `Upload-Length` has the size of the file:

```go source="uploads_test.go"
type StartFile struct {
	TaskID int64  `path:"id"`
	Name   string `query:"name" required:"true" maxLength:"200"`
	Size   int64  `header:"Upload-Length"`
	User   CurrentUser
}

// NewFile stays with the upload.
type NewFile struct {
	ID     string `json:"id"`
	TaskID int64  `json:"taskId"`
	Name   string `json:"name"`
}
```

```go source="uploads_test.go"
// Start runs before the first byte.
func (s *UploadService) Start(ctx context.Context, in StartFile) (NewFile, error) {
	if in.Size > s.files.FreeSpace(ctx) {
		return NewFile{}, apperr.TooLarge("there is no space for this file")
	}
	return NewFile{ID: uuid.New().String(), TaskID: in.TaskID, Name: in.Name}, nil
}
```

An error refuses the upload. gusset keeps the output as JSON, as the payload of a job, and gives it to the next method. The client never sees it.

### Save the file

`Save` gets the path of the complete file, and moves it:

```go source="uploads_test.go"
// Save gets the complete file. A second call finds the row of the first one.
func (s *UploadService) Save(ctx context.Context, file NewFile, path string) error {
	if err := s.files.CreateOnce(ctx, file); err != nil {
		return err
	}
	return os.Rename(path, filepath.Join(s.folder, file.ID))
}
```

`Save` runs before the client gets the last response. The client thus knows that the file is saved.

| `Save` returns                                           | What occurs                                                                          |
| -------------------------------------------------------- | ------------------------------------------------------------------------------------ |
| `nil`                                                    | gusset removes the parts                                                             |
| An error of [`apperr`](errors.md), such as `apperr.Gone` | The client gets the error, and gusset removes the upload. A new attempt cannot help. |
| A different error, or `apperr.Unavailable`               | gusset keeps the file. The client asks again, and `Save` runs again.                 |

- `Save` also runs again if the process stops before its end. So it must permit a second call, as [a job must](background-work.md#permit-a-second-run). Here, `Start` makes the ID, so a second call writes the same row and the same file.
- The file has the mode of a normal new file, usually `0644`. The `umask` of the process changes it.
- Make the move the last step of `Save`. If the file is gone and `Save` did not return `nil`, the client gets a 404 and sends the complete file again.
- `Save` can run for two files at the same time. If two files must not make the same row, use a unique key in the database.
- Do not use `apperr.Conflict` here. For a `tus` client, the status 409 means "ask again".

### Give the space back

The third method is optional. `Cancel(ctx, file)` runs if the client stops the upload with a `DELETE`, or if nobody finishes it. Use it if `Start` changed something, such as a row with the reserved space. If `Save` refuses the file, it must do this itself.

After a crash, `Cancel` can run for a file that `Save` already moved. So let it change only a row that is still open.

## Send a file from the browser

Use [`tus-js-client`](https://github.com/tus/tus-js-client) or [Uppy](https://uppy.io). Put the values for `Start` into the address:

```ts
import { Upload } from "tus-js-client";

const upload = new Upload(file, {
  endpoint: `/api/tasks/${id}/files?name=${encodeURIComponent(file.name)}`,
  chunkSize: 50_000_000,
  retryDelays: [0, 1000, 3000, 10_000],
  onProgress: (sent, total) => show(sent / total),
  onSuccess: () => reload(),
  onError: (error) => {
    if (navigator.onLine) return showError(error);
    addEventListener("online", () => upload.start(), { once: true });
  },
});
upload.start();
```

`onError` runs after the last value of `retryDelays`. If the browser is offline, `tus-js-client` does not wait at all, and calls it at once. With the code above, the upload continues when the network is back.

`chunkSize` must be smaller than the limit of your proxy. gusset ignores the option `metadata`, and does not support `parallelUploads`.

If the page is on a [different origin](web-application.md#use-a-different-origin), gusset adds the headers that the client needs.

## Know what occurs after a failure

| Event                              | What occurs                                                                                             |
| ---------------------------------- | ------------------------------------------------------------------------------------------------------- |
| The connection is lost             | The client asks for the last byte, and continues there. It stops after the last value of `retryDelays`. |
| The browser is offline             | The client stops at once. Your `onError` starts it again.                                               |
| The connection hangs               | The next request of the client stops the old one at once                                                |
| The server restarts                | The client continues, also after a kill                                                                 |
| The client loses the last response | It asks again, and gets "complete". `Save` does not run again.                                          |

gusset checks the access rule for each part. The ID of an upload has 128 random bits, and gusset never writes it to the log.

:::warning
If you run [many processes](processes.md), all parts of an upload must reach the same one. Set sticky sessions in the proxy. If they reach two processes, the file can be damaged or the client gets a 404.
:::

With separate web and background processes, add [`broadcast.Postgres()`](processes.md#send-messages-between-processes). Each process then removes its own old uploads.

## Test an upload

Give each test its own folder, and send the requests of the client:

```go source="uploads_test.go"
begin := httptest.NewRequest(http.MethodPost, "/api/tasks/7/files?name=plan.txt", nil)
begin.Header.Set("Upload-Length", "8")
address := ann.Send(begin).Header().Get("Location")

part := httptest.NewRequest(http.MethodPatch, address, strings.NewReader("the plan"))
part.Header.Set("Upload-Offset", "0")
part.Header.Set("Content-Type", "application/offset+octet-stream")
```

`ann` is a client with the header `Tus-Resumable: 1.0.0`. The test needs no wait, because `Save` runs before the last response.

## Next

- [Input](input.md#get-an-upload): receive a smaller file in one request.
- [Output](output.md#send-a-file): send the file back.
- [Behind a proxy](../operate/proxy.md): the settings of the proxy.
