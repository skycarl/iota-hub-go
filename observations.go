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
	return list[ObservationList](ctx, c, "/observations", filter.query())
}

// IterObservations returns every matching observation, fetching pages as
// needed. It stops after the first error.
func (c *Client) IterObservations(ctx context.Context, filter ObservationFilter) iter.Seq2[*Observation, error] {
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

// CheckObservation looks for your own observation of an event, and otherwise
// for the event. Use it before creating a draft that may already exist.
func (c *Client) CheckObservation(ctx context.Context, request CheckRequest) (*CheckResponse, error) {
	return send[CheckResponse](ctx, c, http.MethodPost, "/observations/check", "", request)
}

// ListObservationFiles returns temporary download links for an observation's
// files. [Client.DownloadFiles] saves them.
func (c *Client) ListObservationFiles(ctx context.Context, observationID string) (*FileList, error) {
	return send[FileList](ctx, c, http.MethodGet, apiPath("observations", observationID, "files"), "", nil)
}
