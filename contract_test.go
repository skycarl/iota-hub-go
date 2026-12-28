package iotahub

import (
	"encoding/json"
	"maps"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

type schema struct {
	Ref                  string            `json:"$ref"`
	Type                 string            `json:"type"`
	AnyOf                []schema          `json:"anyOf"`
	Items                *schema           `json:"items"`
	Enum                 []string          `json:"enum"`
	Properties           map[string]schema `json:"properties"`
	Required             []string          `json:"required"`
	AdditionalProperties json.RawMessage   `json:"additionalProperties"`
}

type document struct {
	Paths      map[string]map[string]json.RawMessage `json:"paths"`
	Components struct {
		Schemas map[string]schema `json:"schemas"`
	} `json:"components"`
}

func loadSpec(t *testing.T) document {
	t.Helper()
	data, err := os.ReadFile("spec/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc document
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

// The models must cover the whole API: every schema and every field, with a
// matching type. Request models must always send every required field.
func TestModelsMatchSpec(t *testing.T) {
	doc := loadSpec(t)
	requests := []any{
		CheckRequest{}, CollectRequest{}, ConnectRequest{}, DeclaredFile{}, DismissRequest{},
		DraftCreateRequest{}, DraftUpdateRequest{}, FinalizeAttachmentRequest{},
		FinalizeUploadRequest{}, InitUploadRequest{}, KeyExchangeRequest{},
		SubmitRequest{},
	}
	responses := []any{
		Attachment{},
		CheckEvent{},
		CheckObservation{},
		CheckResponse{},
		Checks{},
		ConnectStarted{},
		Dismissal{},
		DraftCreated{},
		Event{},
		EventFileLink{},
		EventFileList{},
		EventList{},
		Evidence{},
		FileLink{},
		FileList{},
		FileVersion{},
		Finding{},
		KeyExchangeAccount{},
		KeyExchangeResult{},
		OWC{},
		OWCCandidate{},
		OWCMismatch{},
		OWCResolution{},
		Observation{},
		ObservationList{},
		ObservationMetadata{},
		Readiness{},
		ReportDetails{},
		ReportDoubleStar{},
		ReportDoubleStarHints{},
		ReportEvent{},
		ReportLightCurve{},
		ReportMagnitude{},
		ReportParse{},
		ReportPrediction{},
		ReportRecording{},
		ReportSite{},
		ReportStarB{},
		ReportSubmission{},
		ReportTimingCorrections{},
		ReportTimingDetail{},
		SignInStarted{},
		SkippedCheck{},
		UploadTarget{},
	}
	// Error reads the API's error body itself.
	covered := map[string]bool{"PublicError": true}
	for _, model := range slices.Concat(requests, responses) {
		covered["Public"+reflect.TypeOf(model).Name()] = true
	}
	for name := range doc.Components.Schemas {
		if strings.HasPrefix(name, "Public") && !covered[name] {
			t.Errorf("no model for %s", name)
		}
	}
	for i, model := range slices.Concat(requests, responses) {
		typ := reflect.TypeOf(model)
		t.Run(typ.Name(), func(t *testing.T) {
			want, ok := doc.Components.Schemas["Public"+typ.Name()]
			if !ok {
				t.Fatalf("the API has no schema Public%s", typ.Name())
			}
			sent := map[string]bool{}
			for _, field := range reflect.VisibleFields(typ) {
				name, options, _ := strings.Cut(field.Tag.Get("json"), ",")
				if name == "-" {
					continue
				}
				property, ok := want.Properties[name]
				if !ok {
					t.Errorf("%s: the API has no field %q", field.Name, name)
					continue
				}
				if !fits(field.Type, property) {
					t.Errorf("%s: Go type %v does not fit the API's %q", field.Name, field.Type, name)
				}
				sent[name] = options != "omitempty"
			}
			for name := range want.Properties {
				if _, ok := sent[name]; !ok {
					t.Errorf("the model lacks the field %q", name)
				}
			}
			if i < len(requests) {
				for _, name := range want.Required {
					if !sent[name] {
						t.Errorf("required field %q is not always sent", name)
					}
				}
			}
		})
	}
}

func fits(typ reflect.Type, s schema) bool {
	for _, option := range s.AnyOf {
		if option.Type == "null" {
			continue
		}
		// Null and zero differ for a number or boolean. Requests can leave a
		// zero out instead.
		switch typ.Kind() {
		case reflect.Bool, reflect.Float64:
			return false
		}
		return fits(typ, option)
	}
	if typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if s.Ref != "" {
		return s.Ref == "#/components/schemas/Public"+typ.Name()
	}
	switch s.Type {
	case "string":
		return typ.Kind() == reflect.String
	case "boolean":
		return typ.Kind() == reflect.Bool
	case "integer":
		return typ.Kind() == reflect.Int || typ.Kind() == reflect.Int64
	case "number":
		return typ.Kind() == reflect.Float64
	case "array":
		return typ.Kind() == reflect.Slice && fits(typ.Elem(), *s.Items)
	case "object":
		if typ == reflect.TypeFor[FormFields]() {
			return true
		}
		var value schema
		return typ.Kind() == reflect.Map &&
			json.Unmarshal(s.AdditionalProperties, &value) == nil && fits(typ.Elem(), value)
	}
	return false
}

func TestSlotsMatchSpec(t *testing.T) {
	got := []string{SlotReport, SlotLightcurve, SlotLog, SlotVizier, SlotApertureRecord, SlotAttachment}
	want := slices.Clone(loadSpec(t).Components.Schemas["PublicDeclaredFile"].Properties["slot"].Enum)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("slots are %v, the API has %v", got, want)
	}
}

// Every operation of the API must have a method, named after its operation_id.
func TestOperationsMatchSpec(t *testing.T) {
	client := reflect.TypeFor[*Client]()
	for path, operations := range loadSpec(t).Paths {
		for method, raw := range operations {
			var operation struct {
				ID string `json:"operationId"`
			}
			if err := json.Unmarshal(raw, &operation); err != nil {
				t.Fatal(err)
			}
			name := ""
			for _, word := range strings.Split(strings.TrimPrefix(operation.ID, "public_"), "_") {
				name += strings.ToUpper(word[:1]) + word[1:]
			}
			if _, ok := client.MethodByName(name); !ok {
				t.Errorf("no method %s for %s %s", name, method, path)
			}
		}
	}
}

// Every filter of the API must be sent under its name.
func TestFiltersMatchSpec(t *testing.T) {
	events := EventFilter{
		Status: []string{"a", "b"}, AsteroidID: "a", AsteroidName: "a", StarID: "a", DateFrom: "a", DateTo: "a",
		ObserverNames: []string{"a", "b"}, WaitingFor: "a", AssignedReviewerID: []string{"a"},
		SortBy: "a", SortOrder: "a", Limit: 1, Cursor: "a",
	}
	observations := ObservationFilter{
		ObserverNames: []string{"a", "b"}, EventStatusGroup: "a", SubmissionStatus: "a", AsteroidID: "a",
		AsteroidName: "a", StarID: "a", ResultType: []string{"a"}, UngroupedOnly: true, DateFrom: "a",
		DateTo: "a", SortBy: "a", SortOrder: "a", Limit: 1, Cursor: "a",
	}
	paths := loadSpec(t).Paths
	for path, query := range map[string]url.Values{"/events": events.query(), "/observations": observations.query()} {
		var operation struct {
			Parameters []struct {
				Name string `json:"name"`
				In   string `json:"in"`
			} `json:"parameters"`
		}
		if err := json.Unmarshal(paths[apiPrefix+path]["get"], &operation); err != nil {
			t.Fatal(err)
		}
		var want []string
		for _, parameter := range operation.Parameters {
			if parameter.In == "query" {
				want = append(want, parameter.Name)
			}
		}
		slices.Sort(want)
		if got := slices.Sorted(maps.Keys(query)); !slices.Equal(got, want) {
			t.Errorf("%s: filters are %v, the API has %v", path, got, want)
		}
	}
}
