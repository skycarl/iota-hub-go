package iotahub

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// The types below are named after the schemas in spec/openapi.json, without
// their Public prefix. Fields the API adds later are ignored until this
// package reads them.

// Slots a file can be uploaded to. An observation holds one file per slot,
// and up to 25 attachments.
const (
	SlotReport         = "report"
	SlotLightcurve     = "lightcurve"
	SlotLog            = "log"
	SlotVizier         = "vizier"
	SlotApertureRecord = "aperture_record"
	SlotAttachment     = "attachment"
)

// DeclaredFile is one file a new draft will hold.
type DeclaredFile struct {
	Slot     string `json:"slot"`
	Filename string `json:"filename"`
	Size     int64  `json:"size"`
	// SHA256 is the base64 of the raw digest. When it is set, storage refuses
	// a file whose bytes do not match.
	SHA256 string `json:"sha256,omitempty"`
}

// DraftCreateRequest is the body of [Client.CreateDraft].
type DraftCreateRequest struct {
	Files []DeclaredFile `json:"files"`
	// AutoSubmitWhenClean makes the Hub submit the draft by itself once its
	// checks find nothing. A submitted observation cannot be deleted.
	AutoSubmitWhenClean bool `json:"auto_submit_when_clean"`
}

// DraftCreated is a new draft and one upload target per declared file, in the
// declared order.
type DraftCreated struct {
	Observation Observation    `json:"observation"`
	Uploads     []UploadTarget `json:"uploads"`
}

// SubmitRequest is the body of [Client.SubmitDraft].
type SubmitRequest struct {
	// Version is the version last read. The API refuses with stale_version if
	// the draft changed since. 0 submits the current version.
	Version int `json:"version,omitempty"`
}

// DismissRequest is the body of [Client.DismissFinding].
type DismissRequest struct {
	Note string `json:"note"`
}

// KeyExchangeRequest names the application asking for a key.
type KeyExchangeRequest struct {
	Client string `json:"client,omitempty"`
}

// CollectRequest is the body of [Client.KeyExchangeSignInCollect].
type CollectRequest struct {
	CollectCode string `json:"collect_code"`
}

// String hides the collect code.
func (r CollectRequest) String() string { return "iotahub.CollectRequest" }

// GoString hides the collect code.
func (r CollectRequest) GoString() string { return r.String() }

// DraftUpdateRequest is the body of [Client.UpdateDraft]. Fields left nil or
// empty stay as they are on the Hub.
type DraftUpdateRequest struct {
	// Version is the version last read. The API refuses with stale_version if
	// the draft changed since.
	Version int `json:"version"`
	// OWCLinkChoice is "picked" or "pasted", with OWCEvent, or
	// "proceed_unlinked".
	OWCLinkChoice string `json:"owc_link_choice,omitempty"`
	// OWCEvent is an Occult Watcher Cloud event id or URL.
	OWCEvent string `json:"owc_event,omitempty"`
	// OWCSignupChoice says which of the observer's OWC sign-ups the draft is
	// for: "picked", with OWCSignupRef, or "none".
	OWCSignupChoice string `json:"owc_signup_choice,omitempty"`
	OWCSignupRef    string `json:"owc_signup_ref,omitempty"`
	// OWCComment is shown publicly on Occult Watcher Cloud, at most 44
	// characters.
	OWCComment *string `json:"owc_comment,omitempty"`
	// Comments are notes for the reviewer, at most 4000 characters.
	Comments *string `json:"comments,omitempty"`
	// ConfirmUnnumberedAsteroidID confirms that an asteroid id that is not a
	// number is deliberate.
	ConfirmUnnumberedAsteroidID *bool `json:"confirm_unnumbered_asteroid_id,omitempty"`
	// BypassRequiredFiles allows a positive or unsure observation processed
	// with other software to be submitted without a light curve and log.
	BypassRequiredFiles *bool `json:"bypass_required_files,omitempty"`
	// Clear names fields to send as null, by their JSON name. That clears
	// "owc_comment" and "owc_signup_choice".
	Clear []string `json:"-"`
}

// MarshalJSON writes the fields that are set, and null for those in Clear.
func (r DraftUpdateRequest) MarshalJSON() ([]byte, error) {
	type plain DraftUpdateRequest
	data, err := json.Marshal(plain(r))
	if err != nil || len(r.Clear) == 0 {
		return data, err
	}
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	for _, name := range r.Clear {
		fields[name] = nil
	}
	return json.Marshal(fields)
}

// InitUploadRequest names a file that is about to be uploaded.
type InitUploadRequest struct {
	Filename string `json:"filename"`
	SHA256   string `json:"sha256,omitempty"`
}

// FinalizeUploadRequest commits a file uploaded to a slot.
type FinalizeUploadRequest struct {
	FileKey  string `json:"file_key"`
	Filename string `json:"filename"`
}

// FinalizeAttachmentRequest commits an uploaded attachment.
type FinalizeAttachmentRequest struct {
	AttachmentID string `json:"attachment_id"`
	FileKey      string `json:"file_key"`
	Filename     string `json:"filename"`
}

// UploadTarget is where to send one file. Pass it to [Client.UploadToS3].
type UploadTarget struct {
	Slot      string     `json:"slot"`
	Filename  string     `json:"filename"`
	UploadURL string     `json:"upload_url"`
	Fields    FormFields `json:"fields"`
	FileKey   string     `json:"file_key"`
	// AttachmentID is set only for attachments.
	AttachmentID string `json:"attachment_id"`
}

// FormField is one field of an upload form.
type FormField struct{ Name, Value string }

// FormFields are the fields of an upload form, in the order the API returned
// them. They are sent in that order, which a map would lose.
type FormFields []FormField

// UnmarshalJSON reads a JSON object of strings, keeping its order.
func (f *FormFields) UnmarshalJSON(data []byte) error {
	*f = nil
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if token, err := dec.Token(); err != nil {
		return err
	} else if token != json.Delim('{') {
		return fmt.Errorf("fields is not a JSON object")
	}
	for dec.More() {
		name, err := dec.Token()
		if err != nil {
			return err
		}
		var value string
		if err := dec.Decode(&value); err != nil {
			return err
		}
		*f = append(*f, FormField{Name: name.(string), Value: value})
	}
	return nil
}

// MarshalJSON writes the fields as a JSON object, in order.
func (f FormFields) MarshalJSON() ([]byte, error) {
	var out bytes.Buffer
	out.WriteByte('{')
	for i, field := range f {
		if i > 0 {
			out.WriteByte(',')
		}
		name, err := json.Marshal(field.Name)
		if err != nil {
			return nil, err
		}
		value, err := json.Marshal(field.Value)
		if err != nil {
			return nil, err
		}
		out.Write(name)
		out.WriteByte(':')
		out.Write(value)
	}
	out.WriteByte('}')
	return out.Bytes(), nil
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

// SkippedCheck is a check that did not run. It does not block submission.
type SkippedCheck struct {
	CheckNumber int    `json:"check_number"`
	Code        string `json:"code"`
	Name        string `json:"name"`
	Status      string `json:"status"`
	Reason      string `json:"reason"`
}

// OWC: The observation's link to an Occult Watcher Cloud event.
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

// OWCResolution: The result of matching the report to an Occult Watcher Cloud event.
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

// OWCCandidate: A possible Occult Watcher Cloud event for this observation.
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

// OWCMismatch: A difference between the report and an Occult Watcher Cloud event.
type OWCMismatch struct {
	// 'asteroid_name', 'star' or 'date'.
	Field string `json:"field"`
	// What the report says.
	ReportValue string `json:"report_value"`
	// What OWC says.
	OWCValue string `json:"owc_value"`
}

// Dismissal: A finding dismissal and its explanation. via identifies whether it was made
// through the web app or API, or is null for older records.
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

// FileLink: A time-limited download link for one observation file.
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

// FileList: GET /public/v1/observations/{id}/files.
type FileList struct {
	// Observation the files belong to.
	ObservationID string     `json:"observation_id"`
	Files         []FileLink `json:"files"`
	// Temporary download URL for all files as a ZIP archive, when available.
	ZipURL string `json:"zip_url"`
	// Seconds until the URLs expire.
	ExpiresIn int `json:"expires_in"`
}

// ObservationList: One page of observations.
type ObservationList struct {
	Items []Observation `json:"items"`
	// Pass as the cursor query parameter to get the next page. Null on the last
	// page.
	NextCursor string `json:"next_cursor"`
}

// CheckRequest: Observation details to match against existing records. Text matching ignores
// case and repeated whitespace. asteroid_id and star_catalog are compared only
// when supplied. Station is always compared; omitted, null and empty-string
// values are equivalent.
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

// CheckResponse: The lookup result. found is observation when a matching draft or submission
// belongs to you (the most recent if several match). Its attached event is
// included if available. Otherwise, found is event when a matching event
// exists, or none when neither was found. Other users' observations are not
// returned.
type CheckResponse struct {
	Found       string            `json:"found"`
	Observation *CheckObservation `json:"observation"`
	Event       *CheckEvent       `json:"event"`
}

// CheckObservation: Your matching draft or submitted observation.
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

// CheckEvent: A matching event for the asteroid, star and date.
type CheckEvent struct {
	EventID string `json:"event_id"`
	// Event workflow status, e.g. 'WAITING_FOR_OBSERVATIONS'.
	Status string `json:"status"`
}
