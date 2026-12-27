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
}

// ObservationMetadata is what the Hub read from the report.
type ObservationMetadata struct {
	AsteroidID    string `json:"asteroid_id"`
	AsteroidName  string `json:"asteroid_name"`
	StarCatalog   string `json:"star_catalog"`
	StarID        string `json:"star_id"`
	ObservedAtUTC string `json:"observed_at_utc"`
	ObserverName  string `json:"observer_name"`
	ObserverEmail string `json:"observer_email"`
	ResultType    string `json:"result_type"`
	Station       string `json:"station"`
	Comments      string `json:"comments"`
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
