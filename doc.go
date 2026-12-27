// Package iotahub uploads occultation observations to IOTA Hub through its
// public API, https://iota-hub.com/developers.
//
// [Client.UploadDraft] creates a draft, uploads its files and finalizes it.
// The observer then reviews and submits the draft in the web app, at the
// WebURL of the returned [Observation].
//
// Every error the package returns is an [*Error]. Branch on its Code, which is
// stable, never on its Message. After a canceled call,
// errors.Is(err, context.Canceled) is true.
package iotahub

// Version is the version of this package, sent in the User-Agent header.
const Version = "0.1.0"
