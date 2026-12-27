# iota-hub-go

Go client for the [IOTA Hub](https://iota-hub.com) public API. An occultation
analysis program can use it to upload and submit observations, and to find and
download observations and events.

It covers the whole API, has no dependencies outside the standard library and
needs Go 1.24 or later. Until version 1.0, a minor release can change the Go API.

```bash
go get github.com/skycarl/iota-hub-go
```

## Submit an observation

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

	result, err := client.SubmitFiles(context.Background(), []iotahub.File{
		{Slot: iotahub.SlotReport, Path: "report.json"},
		{Slot: iotahub.SlotLightcurve, Path: "lightcurve.csv"},
		// Name uploads the file under another name.
		{Slot: iotahub.SlotLog, Path: "analysis.log", Name: "analysis_log.txt"},
		{Slot: iotahub.SlotAttachment, Path: "plot.png"},
	}, iotahub.SubmitOptions{
		Progress: func(message string) { fmt.Println(message) },
	})
	if err != nil {
		var hubError *iotahub.Error
		if errors.As(err, &hubError) && hubError.Kind() == iotahub.KindAuth {
			log.Fatal("Check your IOTA Hub API key.")
		}
		log.Fatal(err)
	}
	if result.Outcome == iotahub.OutcomeSubmitted {
		fmt.Println("Submitted.")
	} else {
		fmt.Println("Your observation is a draft. Review it at", result.Observation.WebURL)
	}
}
```

Observers create an API key in the web app. Do not print it or write it to a
log.

`SubmitFiles` uploads the files, waits for the Hub's checks and submits the
observation if they find nothing. Otherwise it stays a draft: the findings are
in `result.Observation.Checks`. Set `NoSubmit` to always leave a draft for the
observer to review and submit in the web app, and `NoWait` to return as soon as
the files are uploaded.

If a call fails after the draft was created, the draft stays, and
`ObservationID` on the error names it.

`SubmitFolder` does the same with the files of a folder, which it assigns by
extension.

## Everything else

- **Drafts:** `ReplaceFile`, `AddAttachment`, `DeleteFile`, `DeleteAttachment`,
  `UpdateDraft`, `RunChecks`, `DismissFinding`, `SubmitDraft`, `DeleteDraft`.
- **Reading:** `GetObservation`, `Observations`, `GetEvent`, `Events`,
  `CheckObservation`, `DownloadFiles`.
- **Keys:** `KeyExchange` and its sign-in calls get a Hub key for a user whose
  OccultWatcher key your program has. `KeyExchangeConnectStart` gets one without
  it: the user approves the connection in a browser. Make these calls with a
  client from `NewWithoutKey`. The Hub must first register an id for your
  program.

The [developer documentation](https://iota-hub.com/developers) explains the
API, the files an observation needs and the JSON report format. For scripts in
Python and the `iota-hub` command, see
[iota-hub-python](https://github.com/skycarl/iota-hub-python).

## Development

```bash
go test ./...
go vet ./...
go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...
```

The client follows the
[conventions shared by IOTA Hub clients](https://github.com/skycarl/iota-hub-python/blob/main/docs/client-conventions.md).
It differs from them in these ways:

- It has no command line, and so no config file, profiles or functions that
  suggest `iota-hub` commands.
- It retries a `409 concurrent_operation` that follows a lost answer.
- It refuses two attachments with the same name, because the Hub would keep
  only one.
- A rejected storage upload or download is never reported as an API key
  problem.

`spec/openapi.json` is a copy of the deployed API document; tests check that
the client covers all of it. To refresh it:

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
