package iotahub

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Outcome is how [Client.SubmitFiles] or [Client.SubmitFolder] ended.
type Outcome string

const (
	// OutcomeSubmitted means the observation is submitted.
	OutcomeSubmitted Outcome = "submitted"
	// OutcomeReady means the draft is ready, and NoSubmit left it a draft.
	OutcomeReady Outcome = "ready"
	// OutcomeNeedsAttention means the draft has open findings, lacks a file or
	// could not be checked.
	OutcomeNeedsAttention Outcome = "needs_attention"
	// OutcomeDraft means NoWait returned before the checks were over.
	OutcomeDraft Outcome = "draft"
)

// SubmitOptions changes what SubmitFiles and SubmitFolder do. The zero value
// uploads, waits for the checks and submits the draft if it is ready.
type SubmitOptions struct {
	// NoSubmit leaves a ready draft for the observer to submit in the web app.
	NoSubmit bool
	// NoWait returns once the files are uploaded. The draft is not submitted.
	NoWait bool
	// AutoSubmitWhenClean makes the Hub submit the draft by itself once its
	// checks find nothing, even with NoSubmit or NoWait.
	AutoSubmitWhenClean bool
	// Timeout limits the wait for the checks. 0 means ten minutes.
	Timeout time.Duration
	// Progress can be nil.
	Progress Progress
}

// SubmitResult is what SubmitFiles or SubmitFolder did.
type SubmitResult struct {
	// Observation is as last read. Its WebURL is the page to send the observer
	// to when Outcome is not OutcomeSubmitted.
	Observation *Observation
	Outcome     Outcome
	// Uploads maps each slot to the name of its file.
	Uploads map[string]string
	// Attachments, Ignored and Symlinks are file names. Only SubmitFolder
	// fills the last two, with files it did not upload.
	Attachments []string
	Ignored     []string
	Symlinks    []string
	// SkippedChecks, AdvisoryFindings and OWCUnresolved describe the draft
	// after its checks. A submitted observation no longer has them.
	SkippedChecks    []SkippedCheck
	AdvisoryFindings []Finding
	OWCUnresolved    bool
}

// SubmitFiles creates a draft with the given files, uploads them, waits for
// the observer checks and submits the draft if it is ready. A draft that is
// not ready stays a draft, and its findings are in Observation.Checks. That is
// not an error; look at Outcome.
//
// If it fails after creating the draft, the draft stays, and the error's
// ObservationID names it. The observer can finish it in the web app, or
// [Client.DeleteDraft] can remove it.
func (c *Client) SubmitFiles(ctx context.Context, files []File, options SubmitOptions) (*SubmitResult, error) {
	if err := checkFiles(files); err != nil {
		return nil, err
	}
	progress := options.Progress
	progress.say("Reading files...")
	declared := make([]DeclaredFile, len(files))
	result := &SubmitResult{Uploads: map[string]string{}}
	for i, file := range files {
		size, digest, err := measure(ctx, file)
		if err != nil {
			return nil, err
		}
		declared[i] = DeclaredFile{Slot: file.Slot, Filename: file.name(), Size: size, SHA256: digest}
		if file.Slot == SlotAttachment {
			result.Attachments = append(result.Attachments, file.name())
		} else {
			result.Uploads[file.Slot] = file.name()
		}
	}

	progress.say("Creating draft (%d files)...", len(files))
	created, err := c.CreateDraft(ctx, DraftCreateRequest{
		Files: declared, AutoSubmitWhenClean: options.AutoSubmitWhenClean,
	}, NewIdempotencyKey())
	if err != nil {
		return nil, err
	}
	if err := c.finishDraft(ctx, created, files, options, result); err != nil {
		var e *Error
		if errors.As(err, &e) {
			if _, ok := e.Details["observation_id"]; !ok {
				e.Details["observation_id"] = created.Observation.ObservationID
			}
		}
		return nil, err
	}
	return result, nil
}

// SubmitFolder does what [Client.SubmitFiles] does with the files [MapFolder]
// finds in a directory.
func (c *Client) SubmitFolder(ctx context.Context, directory string, folder FolderOptions, options SubmitOptions) (*SubmitResult, error) {
	mapping, err := MapFolder(directory, folder)
	if err != nil {
		return nil, err
	}
	result, err := c.SubmitFiles(ctx, mapping.Files(), options)
	if err != nil {
		return nil, err
	}
	result.Ignored = baseNames(mapping.Ignored)
	result.Symlinks = baseNames(mapping.Symlinks)
	return result, nil
}

func (c *Client) finishDraft(ctx context.Context, created *DraftCreated, files []File, options SubmitOptions, result *SubmitResult) error {
	id := created.Observation.ObservationID
	observation, err := c.fillDraft(ctx, created, files, options.Progress)
	if err != nil {
		return err
	}
	result.Observation = observation
	if options.NoWait {
		result.Outcome = OutcomeDraft
		return nil
	}

	observation, err = c.WaitForChecks(ctx, id, options.Timeout, options.Progress)
	if err != nil {
		return err
	}
	result.Observation = observation
	result.SkippedChecks = SkippedChecks(observation)
	result.AdvisoryFindings = AdvisoryFindings(observation.Checks)
	result.OWCUnresolved = OWCUnresolved(observation)
	for _, line := range CheckWarnings(observation) {
		options.Progress.say("%s", line)
	}

	switch {
	case observation.SubmissionStatus == "submitted":
		// AutoSubmitWhenClean got there first.
		result.Outcome = OutcomeSubmitted
	case observation.Readiness == nil || observation.Readiness.State != "ready":
		result.Outcome = OutcomeNeedsAttention
	case options.NoSubmit:
		result.Outcome = OutcomeReady
	default:
		options.Progress.say("Submitting...")
		submitted, err := c.SubmitDraft(ctx, id, SubmitRequest{Version: observation.Version}, NewIdempotencyKey())
		if err != nil {
			return err
		}
		result.Observation = submitted
		result.Outcome = OutcomeSubmitted
	}
	return nil
}

// SkippedChecks returns the checks that did not run. They never block
// submission, so tell the observer about them.
func SkippedChecks(o *Observation) []SkippedCheck {
	if o.Checks == nil {
		return nil
	}
	return o.Checks.Skipped
}

// OWCUnresolved says whether a draft still has no link to an Occult Watcher
// Cloud event, although the Hub looked for one. [Client.UpdateDraft] sets the
// link; the candidates are in OWC.Resolution. This never blocks submission.
func OWCUnresolved(o *Observation) bool {
	if o.SubmissionStatus != "draft" || o.OWC == nil || o.OWC.Resolution == nil {
		return false
	}
	switch o.OWC.Choice {
	case "matched", "picked", "pasted", "report", "proceed_unlinked":
		return false
	}
	return true
}

// advisoryCheckCodes are the checks whose findings the Hub lists on a draft
// made through the API without counting them.
var advisoryCheckCodes = []string{"file_name_consistency"}

// AdvisoryFindings returns the findings that do not block submission. The API
// does not mark them. It leaves them out of OpenFindings, so a finding counts
// as advisory only if that explains the difference exactly.
func AdvisoryFindings(checks *Checks) []Finding {
	if checks == nil {
		return nil
	}
	undismissed := 0
	var advisory []Finding
	for _, finding := range checks.Findings {
		if finding.Dismissal != nil {
			continue
		}
		undismissed++
		if slices.Contains(advisoryCheckCodes, finding.Code) {
			advisory = append(advisory, finding)
		}
	}
	if undismissed-checks.OpenFindings != len(advisory) {
		return nil
	}
	return advisory
}

// CheckWarnings returns lines to show the observer once the checks are over:
// the checks that did not run, and a missing Occult Watcher Cloud link.
func CheckWarnings(o *Observation) []string {
	var lines []string
	if skipped := SkippedChecks(o); len(skipped) > 0 {
		noun := "checks"
		if len(skipped) == 1 {
			noun = "check"
		}
		lines = append(lines, fmt.Sprintf("WARNING: %d %s did not run on %s:", len(skipped), noun, o.ObservationID))
		for _, check := range skipped {
			lines = append(lines, fmt.Sprintf("  [%d] %s: %s", check.CheckNumber, check.Name, check.Reason))
		}
	}
	if !OWCUnresolved(o) {
		return lines
	}
	resolution := o.OWC.Resolution
	line := "WARNING: no OWC link (" + resolution.Status + ")"
	if resolution.Reason != "" {
		line += ": " + resolution.Reason
	}
	lines = append(lines, line)
	if len(resolution.Candidates) > 0 {
		lines = append(lines, "  Candidates:")
	}
	for _, candidate := range resolution.Candidates {
		parts := []string{candidate.OWCEventID, orDash(candidate.Asteroid), orDash(candidate.Star)}
		if candidate.StarMag != nil {
			parts = append(parts, fmt.Sprintf("mag %.2f", *candidate.StarMag))
		}
		if candidate.ClosestApproachUTC != "" {
			parts = append(parts, candidate.ClosestApproachUTC)
		}
		lines = append(lines, "    "+strings.Join(parts, "  "))
	}
	return append(lines, "  You can set the link in the web app. It never blocks submission: "+o.WebURL)
}

func orDash(value string) string {
	if value == "" {
		return "-"
	}
	return value
}
