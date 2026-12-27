package iotahub

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"time"
)

const (
	pollFirst  = 2 * time.Second
	pollGrowth = 1.5
	pollCap    = 10 * time.Second
	// pollTimeout is how long WaitForChecks waits by default.
	pollTimeout = 10 * time.Minute
)

// RunChecks starts a new run of the observer checks.
func (c *Client) RunChecks(ctx context.Context, observationID string) (*Checks, error) {
	return send[Checks](ctx, c, apiCall{
		method: http.MethodPost, path: apiPath("observations", observationID, "validation", "runs"),
	})
}

// DismissRequest is the body of [Client.DismissFinding].
type DismissRequest struct {
	Note string `json:"note"`
}

// DismissFinding dismisses a finding, with a note that says why it is expected.
func (c *Client) DismissFinding(ctx context.Context, observationID, fingerprint, note string) (*Checks, error) {
	return send[Checks](ctx, c, apiCall{
		method: http.MethodPost, path: apiPath("observations", observationID, "validation", "findings", fingerprint, "dismiss"), in: DismissRequest{Note: note},
	})
}

// UndoDismissal makes a dismissed finding count again.
func (c *Client) UndoDismissal(ctx context.Context, observationID, fingerprint string) (*Checks, error) {
	return send[Checks](ctx, c, apiCall{
		method: http.MethodDelete, path: apiPath("observations", observationID, "validation", "findings", fingerprint, "dismiss"),
	})
}

// WaitForChecks polls an observation until its checks are over and returns it.
// It also returns when there is nothing to wait for, such as a draft that
// lacks a required file. The timeout counts the time between polls; 0 means
// ten minutes.
func (c *Client) WaitForChecks(ctx context.Context, observationID string, timeout time.Duration, progress Progress) (*Observation, error) {
	if timeout <= 0 {
		timeout = pollTimeout
	}
	var waited time.Duration
	interval := pollFirst
	for {
		observation, err := c.GetObservation(ctx, observationID)
		if err != nil {
			return nil, err
		}
		if checksDone(observation) {
			return observation, nil
		}
		if waited >= timeout {
			var status any
			if observation.Checks != nil {
				status = observation.Checks.Status
			}
			return nil, newError(CodeTimeout,
				fmt.Sprintf("The checks were still running after %v.", timeout),
				"They continue on the Hub. Open the draft in the web app to see the result.",
				map[string]any{
					"observation_id": observationID,
					"timeout":        timeout.Seconds(),
					"checks_status":  status,
				})
		}
		delay := min(interval, timeout-waited)
		progress.say("Waiting for checks...")
		if err := c.sleep(ctx, delay); err != nil {
			return nil, canceled(err)
		}
		waited += delay
		interval = min(time.Duration(float64(interval)*pollGrowth), pollCap)
	}
}

func checksDone(o *Observation) bool {
	if o.SubmissionStatus == "submitted" {
		return true
	}
	if o.Checks == nil {
		return !slices.Contains(o.NextActions, "poll")
	}
	return o.Checks.Status != "running" && o.Checks.Status != "pending"
}

// Checks is one run of the observer checks.
type Checks struct {
	RunID string `json:"run_id"`
	// Status is "pending", "running", "complete" or "error".
	Status        string `json:"status"`
	ChecksCurrent bool   `json:"checks_current"`
	// OpenFindings counts the findings that block submission. Findings can
	// hold more than that, so use this count to decide.
	OpenFindings      int            `json:"open_findings"`
	DismissedFindings int            `json:"dismissed_findings"`
	Findings          []Finding      `json:"findings"`
	Skipped           []SkippedCheck `json:"skipped"`
}

// Finding is one problem a check found.
type Finding struct {
	Fingerprint string     `json:"fingerprint"`
	CheckNumber int        `json:"check_number"`
	Code        string     `json:"code"`
	Name        string     `json:"name"`
	Severity    string     `json:"severity"`
	Message     string     `json:"message"`
	HowToFix    string     `json:"how_to_fix"`
	DocURL      string     `json:"doc_url"`
	Evidence    []Evidence `json:"evidence"`
	// Dismissal is set when the observer dismissed the finding.
	Dismissal *Dismissal `json:"dismissal"`
}

// Evidence is one value a finding is based on.
type Evidence struct {
	Source        string `json:"source"`
	Field         string `json:"field"`
	Expected      string `json:"expected"`
	ExpectedLabel string `json:"expected_label"`
	Actual        string `json:"actual"`
	ActualLabel   string `json:"actual_label"`
	FileRef       string `json:"file_ref"`
	Mismatch      bool   `json:"mismatch"`
}

// Dismissal is a finding dismissal and its explanation. Via identifies
// whether it was made through the web app or API, or is null for older
// records.
type Dismissal struct {
	// Name of the person who dismissed the finding.
	DismissedBy string `json:"dismissed_by"`
	// ISO 8601 timestamp of the dismissal.
	DismissedAt string `json:"dismissed_at"`
	// Explanation for dismissing the finding.
	Note string `json:"note"`
	// Channel the dismissal was made through.
	Via string `json:"via"`
}

// SkippedCheck is a check that did not run. It does not block submission.
type SkippedCheck struct {
	CheckNumber int    `json:"check_number"`
	Code        string `json:"code"`
	Name        string `json:"name"`
	Status      string `json:"status"`
	Reason      string `json:"reason"`
}
