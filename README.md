# iota-hub-go

Go client for the [IOTA Hub](https://iota-hub.com) public API. It lets an
occultation analysis program upload its files to the Hub as a draft, which the
observer then reviews and submits in the web app.

It has no dependencies outside the standard library and needs Go 1.24 or later.
Until version 1.0, a minor release can change the Go API.

```bash
go get github.com/skycarl/iota-hub-go
```

## Upload a draft

```go
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"

	iotahub "github.com/skycarl/iota-hub-go"
)

func main() {
	client, err := iotahub.New(os.Getenv("IOTA_HUB_API_KEY"),
		iotahub.WithUserAgent("MyProgram/1.0"))
	if err != nil {
		log.Fatal(err)
	}

	draft, err := client.UploadDraft(context.Background(), []iotahub.File{
		{Slot: iotahub.SlotReport, Path: "report.json"},
		{Slot: iotahub.SlotLightcurve, Path: "lightcurve.csv"},
		// Name uploads the file under another name.
		{Slot: iotahub.SlotLog, Path: "analysis.log", Name: "analysis_log.txt"},
		{Slot: iotahub.SlotAttachment, Path: "plot.png"},
	}, func(message string) { fmt.Println(message) })
	if err != nil {
		var hubError *iotahub.Error
		if errors.As(err, &hubError) && hubError.Kind() == iotahub.KindAuth {
			log.Fatal("Check your IOTA Hub API key.")
		}
		log.Fatal(err)
	}
	fmt.Println("Review and submit your observation:", draft.WebURL)
}
```

Observers create an API key in the web app. Do not print it or write it to a
log.

`UploadDraft` returns once the files are uploaded and the Hub's checks have
started. Call `WaitForChecks` to show their findings in your program. If an
upload fails after the draft was created, the draft stays, and
`ObservationID` on the error names it.

To correct an existing draft, use `ReplaceFile`, `AddAttachment`, `DeleteFile`
and `DeleteAttachment`. `DeleteDraft` removes it.

The client does not submit observations or download files. The
[developer documentation](https://iota-hub.com/developers) covers the whole
API, the files an observation needs and the JSON report format. For scripts and
the command line, see [iota-hub-python](https://github.com/skycarl/iota-hub-python).

## Development

```bash
go test ./...
go vet ./...
```

The client follows the
[conventions shared by IOTA Hub clients](https://github.com/skycarl/iota-hub-python/blob/main/docs/client-conventions.md).
It covers uploads only, and differs in three ways: it retries a
`409 concurrent_operation` that follows a lost answer, it refuses two
attachments with the same name, and a rejected storage upload is never
reported as an API key problem.

`spec/openapi.json` is a copy of the deployed API document; tests check the
models against it. To refresh it:

```bash
go run ./internal/openapidrift -update
```

The smoke test uploads a draft to a development deployment and deletes it. Set
`IOTA_HUB_API_KEY` and `IOTA_HUB_BASE_URL`, then run:

```bash
go test -tags smoke -run TestSmoke -v .
```

## License

MIT
