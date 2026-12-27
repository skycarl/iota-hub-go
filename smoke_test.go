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
	draft, err := client.UploadDraft(ctx, []iotahub.File{
		{Slot: iotahub.SlotReport, Path: base + ".xlsx"},
		{Slot: iotahub.SlotLightcurve, Path: base + ".csv"},
		{Slot: iotahub.SlotLog, Path: base + ".pyote_log.txt"},
		{Slot: iotahub.SlotAttachment, Path: attachment, Name: "notes.txt"},
	}, func(message string) { t.Log(message) })
	if err != nil {
		t.Fatal(err)
	}
	id := draft.ObservationID
	defer func() {
		if err := client.DeleteDraft(context.Background(), id); err != nil {
			t.Errorf("draft %s was not deleted: %v", id, err)
		}
	}()
	if draft.WebURL == "" {
		t.Error("the draft has no web_url")
	}

	observation, err := client.WaitForChecks(ctx, id, 0, nil)
	if err != nil {
		t.Fatal(err)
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
}
