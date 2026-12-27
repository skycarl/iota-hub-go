package iotahub

import (
	"context"
	"iter"
	"net/http"
	"net/url"
	"strings"
)

// EventFilter selects and sorts events. Empty fields do not filter.
type EventFilter struct {
	// Status lists workflow statuses; an event with any of them matches.
	Status       []string
	AsteroidID   string
	AsteroidName string
	StarID       string
	// DateFrom and DateTo are ISO 8601 dates or times, in UTC unless they
	// have an offset.
	DateFrom string
	DateTo   string
	// ObserverNames matches events with any of the names.
	ObserverNames []string
	// WaitingFor is "files" or "observations".
	WaitingFor string
	// AssignedReviewerID matches events with any of the ids. "__UNASSIGNED__"
	// matches events without a reviewer.
	AssignedReviewerID []string
	// SortBy is "date_window_utc" or "created_at".
	SortBy string
	// SortOrder is "asc" or "desc".
	SortOrder string
	// Limit is the page size, up to 100. 0 leaves it to the Hub.
	Limit int
	// Cursor is the NextCursor of the page before.
	Cursor string
}

func (f EventFilter) query() url.Values {
	q := url.Values{}
	set(q, "status", strings.Join(f.Status, ","))
	set(q, "asteroid_id", f.AsteroidID)
	set(q, "asteroid_name", f.AsteroidName)
	set(q, "star_id", f.StarID)
	set(q, "date_from", f.DateFrom)
	set(q, "date_to", f.DateTo)
	set(q, "observer_names", f.ObserverNames...)
	set(q, "waiting_for", f.WaitingFor)
	set(q, "assigned_reviewer_id", f.AssignedReviewerID...)
	set(q, "sort_by", f.SortBy)
	set(q, "sort_order", f.SortOrder)
	setLimit(q, f.Limit)
	set(q, "cursor", f.Cursor)
	return q
}

// ListEvents returns one page of events.
func (c *Client) ListEvents(ctx context.Context, filter EventFilter) (*EventList, error) {
	return send[EventList](ctx, c, apiCall{
		method: http.MethodGet, path: "/events", query: filter.query(),
	})
}

// Events returns every matching event, fetching pages as needed. It stops
// after the first error.
func (c *Client) Events(ctx context.Context, filter EventFilter) iter.Seq2[*Event, error] {
	return pages(filter.Cursor, func(cursor string) ([]Event, string, error) {
		filter := filter
		filter.Cursor = cursor
		page, err := c.ListEvents(ctx, filter)
		if err != nil {
			return nil, "", err
		}
		return page.Items, page.NextCursor, nil
	})
}

// GetEvent returns one event.
func (c *Client) GetEvent(ctx context.Context, eventID string) (*Event, error) {
	return send[Event](ctx, c, apiCall{
		method: http.MethodGet, path: apiPath("events", eventID),
	})
}

// ListEventFiles returns temporary download links for an event's files.
// [Client.DownloadFiles] saves them.
func (c *Client) ListEventFiles(ctx context.Context, eventID string) (*EventFileList, error) {
	return send[EventFileList](ctx, c, apiCall{
		method: http.MethodGet, path: apiPath("events", eventID, "files"),
	})
}

// Event is an event as the public API returns it.
type Event struct {
	// Event id.
	EventID string `json:"event_id"`
	// Workflow status, e.g. 'IN_REVIEW'.
	Status string `json:"status"`
	// Asteroid designation.
	AsteroidID string `json:"asteroid_id"`
	// Asteroid name.
	AsteroidName string `json:"asteroid_name"`
	// Star catalog, e.g. 'GAIA'.
	StarCatalog string `json:"star_catalog"`
	// Star identifier within the catalog.
	StarID string `json:"star_id"`
	// UTC date window of the event.
	DateWindowUTC string `json:"date_window_utc"`
	// Observations attached to this event.
	ObservationIDs []string `json:"observation_ids"`
	// Observer names across the attached observations, as the UI shows them.
	ObserverNames []string `json:"observer_names"`
	// User ids of the assigned reviewers.
	AssignedReviewerIDs []string `json:"assigned_reviewer_ids"`
	// ISO 8601 creation timestamp.
	CreatedAt string `json:"created_at"`
	// ISO 8601 last-modified timestamp.
	UpdatedAt string `json:"updated_at"`
	// Public-facing notes shown on the results page.
	PublicNotes string `json:"public_notes"`
	// Current event files, grouped by file type. Null when file information is
	// unavailable or your account cannot view it.
	Files map[string]*FileVersion `json:"files"`
}

// EventList is one page of events.
type EventList struct {
	Items []Event `json:"items"`
	// Pass as the cursor query parameter to get the next page. Null on the last
	// page.
	NextCursor string `json:"next_cursor"`
}

// EventFileList holds the download links of [Client.ListEventFiles].
type EventFileList struct {
	// Event the files belong to.
	EventID string          `json:"event_id"`
	Files   []EventFileLink `json:"files"`
	// Seconds until the URLs expire.
	ExpiresIn int `json:"expires_in"`
}

// EventFileLink is a temporary download link for an event file. Multiple
// files can share the damit or ground_track slot.
type EventFileLink struct {
	// File type, such as occelmnt or attachment.
	Slot string `json:"slot"`
	// Original filename.
	Filename string `json:"filename"`
	// Size in bytes.
	SizeBytes int64 `json:"size_bytes"`
	// Temporary download URL; use without an API key.
	URL string `json:"url"`
	// Seconds until the URL expires.
	ExpiresIn int `json:"expires_in"`
}
