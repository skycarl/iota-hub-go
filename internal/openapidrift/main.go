// Command openapidrift compares spec/openapi.json with the API document
// production serves. Run it from the repository root:
//
//	go run ./internal/openapidrift          # exit 1 if they differ
//	go run ./internal/openapidrift -update  # save the current document
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"reflect"
	"time"
)

const (
	documentURL = "https://iota-hub.com/developers/openapi.json"
	specPath    = "spec/openapi.json"
)

func main() {
	log.SetFlags(0)
	update := flag.Bool("update", false, "save the current document")
	flag.Parse()

	client := http.Client{Timeout: 30 * time.Second}
	response, err := client.Get(documentURL)
	if err != nil {
		log.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		log.Fatalf("%s answered %s", documentURL, response.Status)
	}
	live, err := io.ReadAll(response.Body)
	if err != nil {
		log.Fatal(err)
	}
	liveParts := parse(live)

	if *update {
		if err := os.WriteFile(specPath, live, 0o644); err != nil {
			log.Fatal(err)
		}
		return
	}
	saved, err := os.ReadFile(specPath)
	if err != nil {
		log.Fatal(err)
	}
	if !reflect.DeepEqual(parse(saved), liveParts) {
		log.Fatalf("%s differs from %s; run with -update and review the changes", specPath, documentURL)
	}
	fmt.Println("no drift")
}

// parse returns the parts that describe the API. The rest names the
// deployment that served the document.
func parse(data []byte) [2]any {
	var document struct {
		Paths      any `json:"paths"`
		Components any `json:"components"`
	}
	if err := json.Unmarshal(data, &document); err != nil {
		log.Fatal(err)
	}
	if document.Paths == nil || document.Components == nil {
		log.Fatal("the document does not describe an API")
	}
	return [2]any{document.Paths, document.Components}
}
