//go:build smoke

package iotahub_test

import (
	"context"
	"os"
	"testing"
	"time"

	iotahub "github.com/skycarl/iota-hub-go"
)

// TestSmoke uploads the shared fixture to a live deployment as a draft, waits
// for its checks and deletes it. It never submits, because a submitted
// observation cannot be deleted.
func TestSmoke(t *testing.T) {
	key, baseURL := os.Getenv("IOTA_HUB_API_KEY"), os.Getenv("IOTA_HUB_BASE_URL")
	if key == "" || baseURL == "" {
		t.Fatal("set IOTA_HUB_API_KEY and IOTA_HUB_BASE_URL to a development deployment")
	}
	client, err := iotahub.New(key, iotahub.WithBaseURL(baseURL))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()

	const base = "testdata/clean-observation/20260926_33777_1999_RM158_Observer_POS"
	const attachment = "testdata/observation/20180305_9721_Doty_Observer_POS.csv"
	result, err := client.SubmitFiles(ctx, []iotahub.File{
		{Slot: iotahub.SlotReport, Path: base + ".xlsx"},
		{Slot: iotahub.SlotLightcurve, Path: base + ".csv"},
		{Slot: iotahub.SlotLog, Path: base + ".pyote_log.txt"},
		{Slot: iotahub.SlotAttachment, Path: attachment, Name: "notes.txt"},
	}, iotahub.SubmitOptions{NoSubmit: true, Progress: func(message string) { t.Log(message) }})
	if err != nil {
		t.Fatal(err)
	}
	observation := result.Observation
	id := observation.ObservationID
	defer func() {
		if err := client.DeleteDraft(context.Background(), id); err != nil {
			t.Errorf("draft %s was not deleted: %v", id, err)
		}
	}()
	if result.Outcome != iotahub.OutcomeReady {
		t.Errorf("outcome = %s", result.Outcome)
	}
	if observation.WebURL == "" {
		t.Error("the draft has no web_url")
	}
	if observation.Checks == nil || observation.Checks.Status != "complete" {
		t.Errorf("checks = %+v", observation.Checks)
	}
	if observation.Readiness == nil {
		t.Error("the draft has no readiness")
	} else {
		t.Logf("readiness: %+v", *observation.Readiness)
	}
	for _, slot := range []string{iotahub.SlotReport, iotahub.SlotLightcurve, iotahub.SlotLog} {
		if observation.Files[slot] == nil {
			t.Errorf("slot %s is empty", slot)
		}
	}
	if len(observation.Attachments) != 1 || observation.Attachments[0].Filename != "notes.txt" {
		t.Errorf("attachments = %+v", observation.Attachments)
	}

	if _, err := client.ReplaceFile(ctx, id, iotahub.File{Slot: iotahub.SlotLightcurve, Path: base + ".csv"}); err != nil {
		t.Errorf("ReplaceFile: %v", err)
	}

	updated, err := client.GetObservation(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	comments := "Go client smoke test"
	updated, err = client.UpdateDraft(ctx, id, iotahub.DraftUpdateRequest{Version: updated.Version, Comments: &comments})
	if err != nil {
		t.Errorf("UpdateDraft: %v", err)
	} else if updated.Metadata.Comments != comments {
		t.Errorf("comments = %q", updated.Metadata.Comments)
	}

	found := false
	for draft, err := range client.IterObservations(ctx, iotahub.ObservationFilter{SubmissionStatus: "draft"}) {
		if err != nil {
			t.Errorf("IterObservations: %v", err)
			break
		}
		found = found || draft.ObservationID == id
	}
	if !found {
		t.Error("the draft is not listed")
	}
	if _, err := client.ListEvents(ctx, iotahub.EventFilter{Limit: 1}); err != nil {
		t.Errorf("ListEvents: %v", err)
	}

	directory := t.TempDir()
	paths, err := client.DownloadFiles(ctx, iotahub.SourceObservation, id, directory, iotahub.DownloadOptions{Slot: iotahub.SlotReport})
	if err != nil || len(paths) != 1 {
		t.Fatalf("DownloadFiles = %v, %v", paths, err)
	}
	got, err := iotahub.SHA256Base64(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	if want, _ := iotahub.SHA256Base64(base + ".xlsx"); got != want {
		t.Error("the downloaded report differs from the uploaded one")
	}
}
