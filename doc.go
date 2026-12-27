// Package iotahub is a client for the IOTA Hub public API,
// https://iota-hub.com/developers.
//
// [Client.SubmitFiles] and [Client.SubmitFolder] upload an observation, wait
// for the Hub's checks and submit it. With NoSubmit they leave a draft that the
// observer reviews and submits in the web app, at the WebURL of the
// [Observation]. [Client.DownloadFiles] saves the files of an observation or
// event. The other methods of [Client] each make one API call.
//
// Every error the package returns is an [*Error]. Branch on its Code, which is
// stable, never on its Message. After a canceled call,
// errors.Is(err, context.Canceled) is true.
package iotahub

// Version is the version of this package, sent in the User-Agent header.
const Version = "0.1.0"
