# CLAUDE.md

Guidance for working in this repository.

## Project

`iota-hub-go` is the Go client for the IOTA Hub public API v1, for occultation
analysis programs. It is one package, `iotahub`, at the repository root, with no
dependencies outside the standard library. Keep it that way: programs embed it.

The API lives in a separate private repository. Never name or link that
repository from this public one.

## What defines the behavior

- **`spec/openapi.json`** is a copy of the deployed API document. CI fails if it
  differs from the live one. The client covers the whole API: every operation
  has a method named after its `operation_id`, and every schema and field has a
  Go counterpart. `contract_test.go` enforces this. Do not leave part of the API
  out without a specific reason, and write that reason in the README.
- **[Client conventions](https://github.com/skycarl/iota-hub-python/blob/main/docs/client-conventions.md)**,
  in the Python client's repository, define what all clients share: retries,
  polling, error codes, file selection. The README lists where this client
  differs. Keep that list current, and keep features on par with the Python
  library.

If this repository disagrees with the API document, follow the API document.

## Layout

Files are split by subject. A type lives beside the methods that use it.

```text
client.go          Client, New, options, key and base URL checks
transport.go       Requests to the API: retries, headers, decoding, required fields
list.go            Pagination and query helpers
errors.go          Error, its codes and kinds
drafts.go          Create, change, submit and delete drafts; upload slots
checks.go          Observer checks: run, wait, dismiss
observations.go    Read and look up observations
report.go          What the Hub read from a report
events.go          Read events
keyexchange.go     Get a Hub key: OccultWatcher exchange, browser connection
storage.go         Presigned uploads and file hashing
upload.go          Upload workflow: check files, upload, recover
submit.go          SubmitFiles and SubmitFolder
folder.go          MapFolder: which file goes in which slot
download.go        DownloadFiles
internal/openapidrift   Compares spec/openapi.json with the live document
```

There are two layers. A **call** (`GetObservation`, `CreateDraft`, ...) makes one
API request through `send` and holds no workflow logic. A **workflow**
(`SubmitFiles`, `ReplaceFile`, `WaitForChecks`, `DownloadFiles`, ...) is built
from calls.

## Commands

```bash
go test -race ./...
go vet ./... && go vet -tags smoke ./...
gofmt -l .
go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...

# After a public API change: refresh the copy, then review the diff.
go run ./internal/openapidrift -update
```

The smoke test needs `IOTA_HUB_API_KEY` and `IOTA_HUB_BASE_URL` for a
**development** deployment. It uploads a draft and deletes it:

```bash
go test -tags smoke -run TestSmoke -v .
```

## Conventions

- Every returned error is an `*Error` with a stable `Code`. Wrap the cause in
  `Err`. Callers and tests branch on `Code`, never on `Message`.
- `context.Context` is the first parameter of everything that uses the network.
  A canceled call satisfies `errors.Is(err, context.Canceled)`.
- Iterators are named for what they yield (`Observations`, `Events`); `ListX`
  returns one page.
- Text that the API leaves null is `""`; a null number or boolean is a nil pointer.
  Timestamps stay the API's strings. Unknown fields and values never cause an
  error, so that API additions do not break installed programs.
- Doc comments are full sentences that start with the name. Add a function to
  `example_test.go` for a new workflow.
- Support Windows, macOS and Linux, and Go 1.24, which CI tests. Watch for paths,
  file modes and renames on Windows.
- Prefer the straightforward version. Wait for three uses before extracting a
  helper.

## Credentials

- Never log or print an API key, a collect code or a presigned URL, including in
  errors. Types that hold one have `String` and `GoString` methods that hide it.
- Never send the API key to storage, or follow a redirect with it.

## Releases

A release is a `vX.Y.Z` tag that matches `Version` in `doc.go`; the Go module
proxy keeps it forever, so a tag is never moved or reused. Before v1.0 a minor
release may change the Go API. From v1.0 on, that needs a new major version.

CI Actions are pinned to commit SHAs, with the tag in a comment, and tools to a
version. Adopt a new version only when it is at least 7 days old.

## Issues

File GitHub issues here for client problems outside the current task instead of
fixing them in an unrelated change.
