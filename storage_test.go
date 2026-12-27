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
