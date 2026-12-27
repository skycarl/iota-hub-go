package iotahub

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestFormFieldsKeepOrder(t *testing.T) {
	const data = `{"zeta":"1","key":"a\"b","alpha":"","policy":"e30="}`
	var fields FormFields
	if err := json.Unmarshal([]byte(data), &fields); err != nil {
		t.Fatal(err)
	}
	want := FormFields{{"zeta", "1"}, {"key", `a"b`}, {"alpha", ""}, {"policy", "e30="}}
	if !slices.Equal(fields, want) {
		t.Errorf("fields = %v, want %v", fields, want)
	}
	again, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	if string(again) != data {
		t.Errorf("written as %s, want %s", again, data)
	}
}

func TestFormFieldsRejectOtherShapes(t *testing.T) {
	for _, data := range []string{`[]`, `"a"`, `{"a":1}`, `{"a":{"b":"c"}}`} {
		var fields FormFields
		if err := json.Unmarshal([]byte(data), &fields); err == nil {
			t.Errorf("%s was read as %v", data, fields)
		}
	}
	fields := FormFields{{"old", "x"}}
	if err := json.Unmarshal([]byte("null"), &fields); err != nil || len(fields) != 0 {
		t.Errorf("null was read as %v, %v", fields, err)
	}
}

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
