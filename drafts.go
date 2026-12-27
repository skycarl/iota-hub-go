package iotahub

import (
	"context"
	"net/http"
	"net/url"
	"strings"
)

// The methods in this file each make one API call. Those that take an
// idempotencyKey can be repeated safely with the same key, from
// [NewIdempotencyKey]. Pass "" if you will not repeat the call yourself: the
// client then makes a key for its own retries.

// CreateDraft creates a draft and returns an upload target for each file.
func (c *Client) CreateDraft(ctx context.Context, request DraftCreateRequest, idempotencyKey string) (*DraftCreated, error) {
	idempotencyKey = keyOrNew(idempotencyKey)
	if request.Files == nil {
		request.Files = []DeclaredFile{}
	}
	return send[DraftCreated](ctx, c, http.MethodPost, "/observations/drafts", idempotencyKey, request)
}

// FinalizeDraft commits the uploaded files of a draft and starts its checks.
func (c *Client) FinalizeDraft(ctx context.Context, observationID, idempotencyKey string) (*Observation, error) {
	idempotencyKey = keyOrNew(idempotencyKey)
	return send[Observation](ctx, c, http.MethodPost, apiPath("observations", observationID, "finalize"), idempotencyKey, nil)
}

// GetObservation returns a draft or a submitted observation.
func (c *Client) GetObservation(ctx context.Context, observationID string) (*Observation, error) {
	return send[Observation](ctx, c, http.MethodGet, apiPath("observations", observationID), "", nil)
}

// DeleteDraft deletes a draft. A submitted observation cannot be deleted.
func (c *Client) DeleteDraft(ctx context.Context, observationID string) error {
	return c.do(ctx, apiCall{method: http.MethodDelete, path: apiPath("observations", observationID)})
}

// InitFileUpload returns an upload target for a new file in one slot.
func (c *Client) InitFileUpload(ctx context.Context, observationID, slot string, request InitUploadRequest) (*UploadTarget, error) {
	return send[UploadTarget](ctx, c, http.MethodPost, apiPath("observations", observationID, "files", slot, "upload", "init"), "", request)
}

// FinalizeFileUpload commits a file uploaded to one slot.
func (c *Client) FinalizeFileUpload(ctx context.Context, observationID, slot string, request FinalizeUploadRequest, idempotencyKey string) (*Observation, error) {
	idempotencyKey = keyOrNew(idempotencyKey)
	return send[Observation](ctx, c, http.MethodPost, apiPath("observations", observationID, "files", slot, "upload", "finalize"), idempotencyKey, request)
}

// DeleteFile empties one slot of a draft.
func (c *Client) DeleteFile(ctx context.Context, observationID, slot string) (*Observation, error) {
	return send[Observation](ctx, c, http.MethodDelete, apiPath("observations", observationID, "files", slot), "", nil)
}

// InitAttachmentUpload returns an upload target for one more attachment.
func (c *Client) InitAttachmentUpload(ctx context.Context, observationID string, request InitUploadRequest) (*UploadTarget, error) {
	return send[UploadTarget](ctx, c, http.MethodPost, apiPath("observations", observationID, "attachments", "upload", "init"), "", request)
}

// FinalizeAttachmentUpload commits an uploaded attachment.
func (c *Client) FinalizeAttachmentUpload(ctx context.Context, observationID string, request FinalizeAttachmentRequest, idempotencyKey string) (*Observation, error) {
	idempotencyKey = keyOrNew(idempotencyKey)
	return send[Observation](ctx, c, http.MethodPost, apiPath("observations", observationID, "attachments", "upload", "finalize"), idempotencyKey, request)
}

// DeleteAttachment removes one attachment from a draft.
func (c *Client) DeleteAttachment(ctx context.Context, observationID, attachmentID string) (*Observation, error) {
	return send[Observation](ctx, c, http.MethodDelete, apiPath("observations", observationID, "attachments", attachmentID), "", nil)
}

// UpdateDraft changes the fields of a draft that do not come from its report.
func (c *Client) UpdateDraft(ctx context.Context, observationID string, request DraftUpdateRequest) (*Observation, error) {
	return send[Observation](ctx, c, http.MethodPatch, apiPath("observations", observationID), "", request)
}

// SubmitDraft submits a draft, which cannot be undone. Submitting an
// observation again is safe and returns its current state.
func (c *Client) SubmitDraft(ctx context.Context, observationID string, request SubmitRequest, idempotencyKey string) (*Observation, error) {
	return send[Observation](ctx, c, http.MethodPost, apiPath("observations", observationID, "submit"), keyOrNew(idempotencyKey), request)
}

// RunChecks starts a new run of the observer checks.
func (c *Client) RunChecks(ctx context.Context, observationID string) (*Checks, error) {
	return send[Checks](ctx, c, http.MethodPost, apiPath("observations", observationID, "validation", "runs"), "", nil)
}

// DismissFinding dismisses a finding, with a note that says why it is expected.
func (c *Client) DismissFinding(ctx context.Context, observationID, fingerprint, note string) (*Checks, error) {
	return send[Checks](ctx, c, http.MethodPost, apiPath("observations", observationID, "validation", "findings", fingerprint, "dismiss"), "", DismissRequest{Note: note})
}

// UndoDismissal makes a dismissed finding count again.
func (c *Client) UndoDismissal(ctx context.Context, observationID, fingerprint string) (*Checks, error) {
	return send[Checks](ctx, c, http.MethodDelete, apiPath("observations", observationID, "validation", "findings", fingerprint, "dismiss"), "", nil)
}

func keyOrNew(idempotencyKey string) string {
	if idempotencyKey == "" {
		return NewIdempotencyKey()
	}
	return idempotencyKey
}

func send[T any](ctx context.Context, c *Client, method, path, idempotencyKey string, in any) (*T, error) {
	out := new(T)
	if err := c.do(ctx, apiCall{method: method, path: path, idempotencyKey: idempotencyKey, in: in, out: out}); err != nil {
		return nil, err
	}
	return out, nil
}

func apiPath(segments ...string) string {
	var path strings.Builder
	for _, segment := range segments {
		path.WriteString("/" + url.PathEscape(segment))
	}
	return path.String()
}
