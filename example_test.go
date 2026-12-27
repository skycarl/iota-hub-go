package iotahub_test

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"time"

	iotahub "github.com/skycarl/iota-hub-go"
)

func ExampleClient_SubmitFiles() {
	client, err := iotahub.New(os.Getenv("IOTA_HUB_API_KEY"),
		iotahub.WithUserAgent("MyProgram/1.0"))
	if err != nil {
		log.Fatal(err)
	}
	result, err := client.SubmitFiles(context.Background(), []iotahub.File{
		{Slot: iotahub.SlotReport, Path: "report.json"},
		{Slot: iotahub.SlotLightcurve, Path: "lightcurve.csv"},
		{Slot: iotahub.SlotLog, Path: "analysis_log.txt"},
	}, iotahub.SubmitOptions{
		NoSubmit: true, // the observer reviews the draft first
		Progress: func(message string) { fmt.Println(message) },
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(result.Outcome, result.Observation.WebURL)
}

func ExampleClient_Observations() {
	client, err := iotahub.New(os.Getenv("IOTA_HUB_API_KEY"))
	if err != nil {
		log.Fatal(err)
	}
	drafts := iotahub.ObservationFilter{SubmissionStatus: "draft"}
	for observation, err := range client.Observations(context.Background(), drafts) {
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(observation.Metadata.AsteroidName, observation.WebURL)
	}
}

func ExampleClient_DownloadFiles() {
	client, err := iotahub.New(os.Getenv("IOTA_HUB_API_KEY"))
	if err != nil {
		log.Fatal(err)
	}
	paths, err := client.DownloadFiles(context.Background(), iotahub.SourceObservation,
		"observation-id", "downloads", iotahub.DownloadOptions{})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(paths)
}

// Trade an OccultWatcher key for a Hub key. If no account matches, the user
// approves the request in a browser.
func ExampleClient_KeyExchange() {
	ctx := context.Background()
	client, err := iotahub.NewWithoutKey()
	if err != nil {
		log.Fatal(err)
	}
	const program = "my-program" // the id the Hub registered
	owAPIKey := os.Getenv("OW_API_KEY")

	result, err := client.KeyExchange(ctx, owAPIKey, program)
	var hubError *iotahub.Error
	if errors.As(err, &hubError) && hubError.Code == "no_matching_account" {
		signIn, startErr := client.KeyExchangeSignInStart(ctx, owAPIKey, program)
		if startErr != nil {
			log.Fatal(startErr)
		}
		fmt.Println("Approve the request at", signIn.VerificationURL)
		for {
			time.Sleep(time.Duration(signIn.Interval) * time.Second)
			result, err = client.KeyExchangeSignInCollect(ctx, signIn.RequestID, signIn.CollectCode)
			if !errors.As(err, &hubError) || hubError.Code != "sign_in_pending" {
				break
			}
		}
	}
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("Connected as", result.Account.Email) // store result.APIKey safely
}

// Connect a program that has no OccultWatcher key. The user compares the code
// and approves in a browser.
func ExampleClient_KeyExchangeConnectStart() {
	ctx := context.Background()
	client, err := iotahub.NewWithoutKey()
	if err != nil {
		log.Fatal(err)
	}
	started, err := client.KeyExchangeConnectStart(ctx, "my-program") // the id the Hub registered
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("Approve the code", started.UserCode, "at", started.VerificationURL)
	for {
		time.Sleep(time.Duration(started.Interval) * time.Second)
		result, err := client.KeyExchangeSignInCollect(ctx, started.RequestID, started.CollectCode)
		var hubError *iotahub.Error
		if errors.As(err, &hubError) && hubError.Code == "sign_in_pending" {
			continue
		}
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println("Connected as", result.Account.Email) // store result.APIKey safely
		return
	}
}

func ExampleError() {
	_, err := iotahub.New("")
	var hubError *iotahub.Error
	if errors.As(err, &hubError) && hubError.Kind() == iotahub.KindAuth {
		fmt.Println(hubError.Code)
	}
	// Output: missing_api_key
}
