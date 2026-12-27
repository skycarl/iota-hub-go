package iotahub

import "testing"

// Nulls, unknown fields and unknown values must not break the client.
func TestObservationIsReadLeniently(t *testing.T) {
	hub := serveAnswers(t, answer{status: 200, body: observationJSON(map[string]any{
		"submitted_at": nil,
		"status":       "a status added later",
		"next_actions": []string{"a_verb_added_later", "poll"},
		"new_field":    map[string]any{"a": []int{1}},
		"files": map[string]any{
			"report": map[string]any{"slot": "report", "filename": "a.xlsx", "size_bytes": 5_000_000_000, "uploaded_at": "x"},
			"log":    nil,
		},
		"checks":    nil,
		"readiness": map[string]any{"state": "needs_attention", "open_findings": 2},
	})})
	c, _ := newTestClient(t, hub.URL)
	o, err := c.GetObservation(t.Context(), "obs-1")
	if err != nil {
		t.Fatal(err)
	}
	if o.SubmittedAt != "" || o.Checks != nil || o.Readiness == nil || o.Readiness.OpenFindings != 2 || len(o.NextActions) != 2 {
		t.Errorf("observation = %+v", o)
	}
	if report := o.Files[SlotReport]; report == nil || report.SizeBytes != 5_000_000_000 || o.Files[SlotLog] != nil {
		t.Errorf("files = %v", o.Files)
	}
}
