package iotahub

import (
	"context"
	"iter"
	"net/http"
	"net/url"
)

// ObservationFilter selects and sorts observations. Empty fields do not filter.
type ObservationFilter struct {
	// ObserverNames matches observations by any of the names.
	ObserverNames []string
	// EventStatusGroup is "in_review" or "complete".
	EventStatusGroup string
	// SubmissionStatus is "submitted", which is the default, or "draft" for
	// your own drafts.
	SubmissionStatus string
	AsteroidID       string
	AsteroidName     string
	StarID           string
	// ResultType matches any of "POS", "NEG" and "UNSURE".
	ResultType []string
	// UngroupedOnly leaves out observations that belong to an event.
	UngroupedOnly bool
	// DateFrom and DateTo are ISO 8601 dates or times, in UTC unless they
	// have an offset. They compare the time of the observation.
	DateFrom string
	DateTo   string
	// SortBy can only be "observed_at".
	SortBy string
	// SortOrder is "asc" or "desc".
	SortOrder string
	// Limit is the page size, up to 100. 0 leaves it to the Hub.
	Limit int
	// Cursor is the NextCursor of the page before.
	Cursor string
}

func (f ObservationFilter) query() url.Values {
	q := url.Values{}
	set(q, "observer_names", f.ObserverNames...)
	set(q, "event_status_group", f.EventStatusGroup)
	set(q, "submission_status", f.SubmissionStatus)
	set(q, "asteroid_id", f.AsteroidID)
	set(q, "asteroid_name", f.AsteroidName)
	set(q, "star_id", f.StarID)
	set(q, "result_type", f.ResultType...)
	if f.UngroupedOnly {
		q.Set("ungrouped_only", "true")
	}
	set(q, "date_from", f.DateFrom)
	set(q, "date_to", f.DateTo)
	set(q, "sort_by", f.SortBy)
	set(q, "sort_order", f.SortOrder)
	setLimit(q, f.Limit)
	set(q, "cursor", f.Cursor)
	return q
}

// ListObservations returns one page of observations.
func (c *Client) ListObservations(ctx context.Context, filter ObservationFilter) (*ObservationList, error) {
	return send[ObservationList](ctx, c, apiCall{
		method: http.MethodGet, path: "/observations", query: filter.query(),
	})
}

// Observations returns every matching observation, fetching pages as
// needed. It stops after the first error.
func (c *Client) Observations(ctx context.Context, filter ObservationFilter) iter.Seq2[*Observation, error] {
	return pages(filter.Cursor, func(cursor string) ([]Observation, string, error) {
		filter := filter
		filter.Cursor = cursor
		page, err := c.ListObservations(ctx, filter)
		if err != nil {
			return nil, "", err
		}
		return page.Items, page.NextCursor, nil
	})
}

// GetObservation returns a draft or a submitted observation.
func (c *Client) GetObservation(ctx context.Context, observationID string) (*Observation, error) {
	return send[Observation](ctx, c, apiCall{
		method: http.MethodGet, path: apiPath("observations", observationID),
	})
}

// CheckObservation looks for your own observation of an event, and otherwise
// for the event. Use it before creating a draft that may already exist.
func (c *Client) CheckObservation(ctx context.Context, request CheckRequest) (*CheckResponse, error) {
	return send[CheckResponse](ctx, c, apiCall{
		method: http.MethodPost, path: "/observations/check", in: request,
	})
}

// ListObservationFiles returns temporary download links for an observation's
// files. [Client.DownloadFiles] saves them.
func (c *Client) ListObservationFiles(ctx context.Context, observationID string) (*FileList, error) {
	return send[FileList](ctx, c, apiCall{
		method: http.MethodGet, path: apiPath("observations", observationID, "files"),
	})
}

// Observation is a draft or a submitted observation. Text the API leaves null
// is an empty string here.
type Observation struct {
	ObservationID string `json:"observation_id"`
	EventID       string `json:"event_id"`
	// WebURL is the observation's page in the web app.
	WebURL string `json:"web_url"`
	// Version changes with every edit of the observation.
	Version int `json:"version"`
	// Status is "draft", "submitted", "amended" or "locked".
	Status           string `json:"status"`
	SubmissionStatus string `json:"submission_status"`
	CreatedAt        string `json:"created_at"`
	UpdatedAt        string `json:"updated_at"`
	SubmittedAt      string `json:"submitted_at"`
	// AmendedAt and AmendmentCount describe changes made after submission.
	AmendedAt      string `json:"amended_at"`
	AmendmentCount int    `json:"amendment_count"`
	CreatedVia     string `json:"created_via"`
	ObserverUserID string `json:"observer_user_id"`
	// NextActions lists what can be done next. Ignore values you do not know.
	NextActions []string            `json:"next_actions"`
	Metadata    ObservationMetadata `json:"metadata"`
	// Files maps each slot to its file. A slot without one maps to nil.
	Files       map[string]*FileVersion `json:"files"`
	Attachments []Attachment            `json:"attachments"`
	// ReportParse says whether the Hub could read the report.
	ReportParse *ReportParse `json:"report_parse"`
	Checks      *Checks      `json:"checks"`
	Readiness   *Readiness   `json:"readiness"`
	// OWC is the link to an Occult Watcher Cloud event.
	OWC *OWC `json:"owc"`
	// ReportDetails and ReportSite are what the Hub read from the report, as
	// the report gives it.
	ReportDetails *ReportDetails `json:"report_details"`
	ReportSite    *ReportSite    `json:"report_site"`
}

// ObservationList is one page of observations.
type ObservationList struct {
	Items []Observation `json:"items"`
	// Pass as the cursor query parameter to get the next page. Null on the last
	// page.
	NextCursor string `json:"next_cursor"`
}

// ObservationMetadata is what the Hub read from the report.
type ObservationMetadata struct {
	AsteroidID                  string `json:"asteroid_id"`
	AsteroidName                string `json:"asteroid_name"`
	StarCatalog                 string `json:"star_catalog"`
	StarID                      string `json:"star_id"`
	ObservedAtUTC               string `json:"observed_at_utc"`
	ObserverName                string `json:"observer_name"`
	ObserverEmail               string `json:"observer_email"`
	ResultType                  string `json:"result_type"`
	Station                     string `json:"station"`
	Comments                    string `json:"comments"`
	BypassRequiredFiles         bool   `json:"bypass_required_files"`
	ConfirmUnnumberedAsteroidID bool   `json:"confirm_unnumbered_asteroid_id"`
	// OWCComment is shown publicly on Occult Watcher Cloud.
	OWCComment string `json:"owc_comment"`
}

// FileVersion is the current file of a slot.
type FileVersion struct {
	Slot        string `json:"slot"`
	Filename    string `json:"filename"`
	SizeBytes   int64  `json:"size_bytes"`
	ContentType string `json:"content_type"`
	UploadedAt  string `json:"uploaded_at"`
}

// Attachment is an extra file, such as a plot.
type Attachment struct {
	AttachmentID string `json:"attachment_id"`
	Slot         string `json:"slot"`
	Filename     string `json:"filename"`
	SizeBytes    int64  `json:"size_bytes"`
	UploadedAt   string `json:"uploaded_at"`
}

// ReportParse is the outcome of reading the report.
type ReportParse struct {
	Status  string `json:"status"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Readiness says what stands between a draft and its submission.
type Readiness struct {
	// State is "in_progress", "checking", "needs_attention" or "ready".
	State             string   `json:"state"`
	MissingRequired   []string `json:"missing_required"`
	OpenFindings      int      `json:"open_findings"`
	DismissedFindings int      `json:"dismissed_findings"`
	ChecksCurrent     bool     `json:"checks_current"`
	EventFilesBlocked bool     `json:"event_files_blocked"`
	SubmitInProgress  bool     `json:"submit_in_progress"`
	LatestRunID       string   `json:"latest_run_id"`
}

// OWC is the observation's link to an Occult Watcher Cloud event.
type OWC struct {
	// 'matched' (the server's auto-match, or a confirmed match), 'picked' (a
	// candidate chosen), 'pasted' (a link supplied), 'report' (the OWC event the
	// JSON report named — see resolution.report_check), 'proceed_unlinked'
	// (deliberately no link), or null (unresolved).
	Choice string `json:"choice"`
	// The linked OWC event, when there is one.
	OWCEventID string `json:"owc_event_id"`
	// The linked event on Occult Watcher Cloud.
	OWCEventURL string `json:"owc_event_url"`
	// Drafts only: the server's auto-match outcome. Null until the first check run
	// after the report is finalized has resolved it.
	Resolution *OWCResolution `json:"resolution"`
	// The OWC sign-up (station) this upload is for: that station's ref on the
	// linked event's OWC station list. Null when none is named. Set it on a draft
	// with owc_signup_choice: 'picked'; otherwise the server names one at submit
	// when it is unambiguous (the report's station number matches one of your
	// sign-ups, or you have only one).
	SignupRef string `json:"signup_ref"`
	// How signup_ref was named: 'picked' (by the client), 'auto' (by the server at
	// submit), 'none' (the observer said this upload is not for one of their
	// sign-ups), or null (nothing named yet).
	SignupChoice string `json:"signup_choice"`
}

// OWCResolution is the result of matching the report to an Occult Watcher
// Cloud event.
type OWCResolution struct {
	// 'matched' (selected automatically), 'not_found', 'ambiguous' (see
	// candidates), 'mismatch' (one event found, but it disagrees with the report —
	// see mismatches), 'error' (OWC unreachable; the next check run retries) or
	// 'skipped' (not a numbered asteroid).
	Status string `json:"status"`
	// Explanation.
	Reason string `json:"reason"`
	// The event the matcher chose ('matched' or 'mismatch')
	OWCEventID string `json:"owc_event_id"`
	// The OWC events considered.
	Candidates []OWCCandidate `json:"candidates"`
	// Set when status is 'mismatch'.
	Mismatches []OWCMismatch `json:"mismatches"`
	// ISO 8601 timestamp.
	ResolvedAt string `json:"resolved_at"`
	// The OWC event the JSON report named
	// (report_details.prediction.owc_event_id), when this resolution checked it.
	// Null otherwise.
	ReportOWCEventID string `json:"report_owc_event_id"`
	// What OWC said about report_owc_event_id: 'verified' (it is the link),
	// 'not_found' or 'mismatch' (dropped: OWC has no such event, or it is for
	// another asteroid or star; the rest of this resolution is the Hub's own
	// match), or 'unverified' (OWC could not be reached; it is the link, and the
	// next check run tries again). Null when the report named no event.
	ReportCheck string `json:"report_check"`
}

// OWCCandidate is a possible Occult Watcher Cloud event for this
// observation.
type OWCCandidate struct {
	// OWC event id.
	OWCEventID string `json:"owc_event_id"`
	// The event on Occult Watcher Cloud.
	OWCEventURL string `json:"owc_event_url"`
	// OWC's asteroid label.
	Asteroid string `json:"asteroid"`
	// OWC's star designation.
	Star string `json:"star"`
	// Star magnitude.
	StarMag *float64 `json:"star_mag"`
	// Closest approach, as OWC formats it.
	ClosestApproachUTC string `json:"closest_approach_utc"`
	// Magnitude drop.
	MagDrop *float64 `json:"mag_drop"`
}

// OWCMismatch is a difference between the report and an Occult Watcher Cloud
// event.
type OWCMismatch struct {
	// 'asteroid_name', 'star' or 'date'.
	Field string `json:"field"`
	// What the report says.
	ReportValue string `json:"report_value"`
	// What OWC says.
	OWCValue string `json:"owc_value"`
}

// FileList holds the download links of [Client.ListObservationFiles].
type FileList struct {
	// Observation the files belong to.
	ObservationID string     `json:"observation_id"`
	Files         []FileLink `json:"files"`
	// Temporary download URL for all files as a ZIP archive, when available.
	ZipURL string `json:"zip_url"`
	// Seconds until the URLs expire.
	ExpiresIn int `json:"expires_in"`
}

// FileLink is a time-limited download link for one observation file.
type FileLink struct {
	// File type, such as lightcurve or attachment.
	Slot string `json:"slot"`
	// Original filename.
	Filename string `json:"filename"`
	// Size in bytes.
	SizeBytes int64 `json:"size_bytes"`
	// Temporary download URL; use without an API key.
	URL string `json:"url"`
	// Seconds until the URL expires.
	ExpiresIn int `json:"expires_in"`
	// The attachment's id; null for the fixed slots.
	AttachmentID string `json:"attachment_id"`
}

// CheckRequest holds the observation details to match against existing
// records. Text matching ignores case and repeated whitespace. asteroid_id
// and star_catalog are compared only when supplied. Station is always
// compared; omitted, null and empty-string values are equivalent.
type CheckRequest struct {
	// Asteroid number. Without it only your own observations are searched: events
	// are looked up by asteroid number.
	AsteroidID string `json:"asteroid_id,omitempty"`
	// Asteroid name.
	AsteroidName string `json:"asteroid_name"`
	// Star catalog, e.g. 'TYC', 'UCAC4', 'GAIA'.
	StarCatalog string `json:"star_catalog,omitempty"`
	// Star identifier.
	StarID string `json:"star_id"`
	// UTC date of the observation, YYYY-MM-DD.
	ObservedDate string `json:"observed_date"`
	// Station number for a multi-station observer ('2' for '…_POS-2.xlsx' or
	// '…_Dunham_2_POS.xlsx'); omit for a single station.
	Station string `json:"station,omitempty"`
}

// CheckResponse is the lookup result. Found is "observation" when a matching
// draft or submission belongs to you (the most recent if several match). Its
// attached event is included if available. Otherwise, found is event when a
// matching event exists, or none when neither was found. Other users'
// observations are not returned.
type CheckResponse struct {
	Found       string            `json:"found"`
	Observation *CheckObservation `json:"observation"`
	Event       *CheckEvent       `json:"event"`
}

// CheckObservation is your matching draft or submitted observation.
type CheckObservation struct {
	ObservationID string `json:"observation_id"`
	// 'draft', 'submitted', 'amended' (a file replaced after submit) or 'locked'
	// (its event is in review or later)
	Status string `json:"status"`
	// How many times files were replaced after submit.
	AmendmentCount int `json:"amendment_count"`
	// The observation (or draft editor) in the web app.
	WebURL string `json:"web_url"`
}

// CheckEvent is a matching event for the asteroid, star and date.
type CheckEvent struct {
	EventID string `json:"event_id"`
	// Event workflow status, e.g. 'WAITING_FOR_OBSERVATIONS'.
	Status string `json:"status"`
}
