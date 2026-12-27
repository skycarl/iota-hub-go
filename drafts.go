package iotahub

import (
	"context"
	"net/http"
	"net/url"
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
	return send[Observation](ctx, c, http.MethodPost, observationPath(observationID, "finalize"), idempotencyKey, nil)
}

// GetObservation returns a draft or a submitted observation.
func (c *Client) GetObservation(ctx context.Context, observationID string) (*Observation, error) {
	return send[Observation](ctx, c, http.MethodGet, observationPath(observationID), "", nil)
}

// DeleteDraft deletes a draft. A submitted observation cannot be deleted.
func (c *Client) DeleteDraft(ctx context.Context, observationID string) error {
	return c.call(ctx, http.MethodDelete, observationPath(observationID), "", nil, nil)
}

// InitFileUpload returns an upload target for a new file in one slot.
func (c *Client) InitFileUpload(ctx context.Context, observationID, slot string, request InitUploadRequest) (*UploadTarget, error) {
	return send[UploadTarget](ctx, c, http.MethodPost, observationPath(observationID, "files", slot, "upload", "init"), "", request)
}

// FinalizeFileUpload commits a file uploaded to one slot.
func (c *Client) FinalizeFileUpload(ctx context.Context, observationID, slot string, request FinalizeUploadRequest, idempotencyKey string) (*Observation, error) {
	idempotencyKey = keyOrNew(idempotencyKey)
	return send[Observation](ctx, c, http.MethodPost, observationPath(observationID, "files", slot, "upload", "finalize"), idempotencyKey, request)
}

// DeleteFile empties one slot of a draft.
func (c *Client) DeleteFile(ctx context.Context, observationID, slot string) (*Observation, error) {
	return send[Observation](ctx, c, http.MethodDelete, observationPath(observationID, "files", slot), "", nil)
}

// InitAttachmentUpload returns an upload target for one more attachment.
func (c *Client) InitAttachmentUpload(ctx context.Context, observationID string, request InitUploadRequest) (*UploadTarget, error) {
	return send[UploadTarget](ctx, c, http.MethodPost, observationPath(observationID, "attachments", "upload", "init"), "", request)
}

// FinalizeAttachmentUpload commits an uploaded attachment.
func (c *Client) FinalizeAttachmentUpload(ctx context.Context, observationID string, request FinalizeAttachmentRequest, idempotencyKey string) (*Observation, error) {
	idempotencyKey = keyOrNew(idempotencyKey)
	return send[Observation](ctx, c, http.MethodPost, observationPath(observationID, "attachments", "upload", "finalize"), idempotencyKey, request)
}

// DeleteAttachment removes one attachment from a draft.
func (c *Client) DeleteAttachment(ctx context.Context, observationID, attachmentID string) (*Observation, error) {
	return send[Observation](ctx, c, http.MethodDelete, observationPath(observationID, "attachments", attachmentID), "", nil)
}

func keyOrNew(idempotencyKey string) string {
	if idempotencyKey == "" {
		return NewIdempotencyKey()
	}
	return idempotencyKey
}

func send[T any](ctx context.Context, c *Client, method, path, idempotencyKey string, in any) (*T, error) {
	out := new(T)
	if err := c.call(ctx, method, path, idempotencyKey, in, out); err != nil {
		return nil, err
	}
	return out, nil
}

func observationPath(observationID string, rest ...string) string {
	path := "/observations/" + url.PathEscape(observationID)
	for _, segment := range rest {
		path += "/" + url.PathEscape(segment)
	}
	return path
}
