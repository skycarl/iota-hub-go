package iotahub

import (
	"encoding/json"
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

// Every model field must exist in the API's schema with a matching type, and
// request models must send every required field.
func TestModelsMatchSpec(t *testing.T) {
	doc := loadSpec(t)
	requests := []any{
		DeclaredFile{}, DraftCreateRequest{}, InitUploadRequest{},
		FinalizeUploadRequest{}, FinalizeAttachmentRequest{},
	}
	responses := []any{
		DraftCreated{}, UploadTarget{}, Observation{}, ObservationMetadata{},
		FileVersion{}, Attachment{}, ReportParse{}, Readiness{}, Checks{},
		Finding{}, Evidence{}, SkippedCheck{},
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
		if option.Type != "null" {
			return fits(typ, option)
		}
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

func TestOperationsMatchSpec(t *testing.T) {
	paths := loadSpec(t).Paths
	for _, operation := range []string{
		"post /observations/drafts",
		"get /observations/{observation_id}",
		"delete /observations/{observation_id}",
		"post /observations/{observation_id}/finalize",
		"delete /observations/{observation_id}/files/{slot}",
		"post /observations/{observation_id}/files/{slot}/upload/init",
		"post /observations/{observation_id}/files/{slot}/upload/finalize",
		"post /observations/{observation_id}/attachments/upload/init",
		"post /observations/{observation_id}/attachments/upload/finalize",
		"delete /observations/{observation_id}/attachments/{attachment_id}",
	} {
		method, path, _ := strings.Cut(operation, " ")
		if _, ok := paths[apiPrefix+path][method]; !ok {
			t.Errorf("the API has no operation %s", operation)
		}
	}
}
