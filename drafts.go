package iotahub

import (
	"context"
	"encoding/json"
	"net/http"
)

// The methods in this file each make one API call. Those that take an
// idempotencyKey can be repeated safely with the same key, from
// [NewIdempotencyKey]. Pass "" if you will not repeat the call yourself: the
// client then makes a key for its own retries.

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

// CreateDraft creates a draft and returns an upload target for each file.
func (c *Client) CreateDraft(ctx context.Context, request DraftCreateRequest, idempotencyKey string) (*DraftCreated, error) {
	if request.Files == nil {
		request.Files = []DeclaredFile{}
	}
	return send[DraftCreated](ctx, c, apiCall{
		method: http.MethodPost, path: "/observations/drafts", idempotencyKey: keyOrNew(idempotencyKey), in: request,
	})
}

// FinalizeDraft commits the uploaded files of a draft and starts its checks.
func (c *Client) FinalizeDraft(ctx context.Context, observationID, idempotencyKey string) (*Observation, error) {
	return send[Observation](ctx, c, apiCall{
		method: http.MethodPost, path: apiPath("observations", observationID, "finalize"), idempotencyKey: keyOrNew(idempotencyKey),
	})
}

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

// UpdateDraft changes the fields of a draft that do not come from its report.
func (c *Client) UpdateDraft(ctx context.Context, observationID string, request DraftUpdateRequest) (*Observation, error) {
	return send[Observation](ctx, c, apiCall{
		method: http.MethodPatch, path: apiPath("observations", observationID), in: request,
	})
}

// SubmitRequest is the body of [Client.SubmitDraft].
type SubmitRequest struct {
	// Version is the version last read. The API refuses with stale_version if
	// the draft changed since. 0 submits the current version.
	Version int `json:"version,omitempty"`
}

// SubmitDraft submits a draft. Submitting an observation again is safe and
// returns its current state.
func (c *Client) SubmitDraft(ctx context.Context, observationID string, request SubmitRequest, idempotencyKey string) (*Observation, error) {
	return send[Observation](ctx, c, apiCall{
		method: http.MethodPost, path: apiPath("observations", observationID, "submit"), idempotencyKey: keyOrNew(idempotencyKey), in: request,
	})
}

// DeleteDraft deletes a draft. A submitted observation cannot be deleted.
func (c *Client) DeleteDraft(ctx context.Context, observationID string) error {
	return c.do(ctx, apiCall{method: http.MethodDelete, path: apiPath("observations", observationID)})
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

// InitFileUpload returns an upload target for a new file in one slot.
func (c *Client) InitFileUpload(ctx context.Context, observationID, slot string, request InitUploadRequest) (*UploadTarget, error) {
	return send[UploadTarget](ctx, c, apiCall{
		method: http.MethodPost, path: apiPath("observations", observationID, "files", slot, "upload", "init"), in: request,
	})
}

// FinalizeFileUpload commits a file uploaded to one slot.
func (c *Client) FinalizeFileUpload(ctx context.Context, observationID, slot string, request FinalizeUploadRequest, idempotencyKey string) (*Observation, error) {
	return send[Observation](ctx, c, apiCall{
		method: http.MethodPost, path: apiPath("observations", observationID, "files", slot, "upload", "finalize"), idempotencyKey: keyOrNew(idempotencyKey), in: request,
	})
}

// DeleteFile empties one slot of a draft.
func (c *Client) DeleteFile(ctx context.Context, observationID, slot string) (*Observation, error) {
	return send[Observation](ctx, c, apiCall{
		method: http.MethodDelete, path: apiPath("observations", observationID, "files", slot),
	})
}

// InitAttachmentUpload returns an upload target for one more attachment.
func (c *Client) InitAttachmentUpload(ctx context.Context, observationID string, request InitUploadRequest) (*UploadTarget, error) {
	return send[UploadTarget](ctx, c, apiCall{
		method: http.MethodPost, path: apiPath("observations", observationID, "attachments", "upload", "init"), in: request,
	})
}

// FinalizeAttachmentUpload commits an uploaded attachment.
func (c *Client) FinalizeAttachmentUpload(ctx context.Context, observationID string, request FinalizeAttachmentRequest, idempotencyKey string) (*Observation, error) {
	return send[Observation](ctx, c, apiCall{
		method: http.MethodPost, path: apiPath("observations", observationID, "attachments", "upload", "finalize"), idempotencyKey: keyOrNew(idempotencyKey), in: request,
	})
}

// DeleteAttachment removes one attachment from a draft.
func (c *Client) DeleteAttachment(ctx context.Context, observationID, attachmentID string) (*Observation, error) {
	return send[Observation](ctx, c, apiCall{
		method: http.MethodDelete, path: apiPath("observations", observationID, "attachments", attachmentID),
	})
}
