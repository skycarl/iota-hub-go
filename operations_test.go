package iotahub

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const (
	checksAnswer   = `{"run_id":"run-1","status":"running"}`
	exchangeAnswer = `{"api_key":"` + testKey + `","key_id":"abc123","expires_at":"x","scopes":["read"],"account":{"email":"a@example.org"},"client":"gopyote"}`
	signInAnswer   = `{"request_id":"req-1","collect_code":"` + testCollect + `","verification_url":"https://hub.example.org/s","expires_at":"x","expires_in":600,"interval":5,"client":"gopyote"}`
	connectAnswer  = `{"request_id":"req-1","collect_code":"` + testCollect + `","verification_url":"https://hub.example.org/s","expires_at":"x","expires_in":600,"interval":5,"client":"gopyote","user_code":"BCDF-GHJK"}`
	testOWKey      = "owsecret-123"
	testCollect    = "collectsecret"
)

func pointer[T any](v T) *T { return &v }

// result drops the value of a call.
func result[T any](_ T, err error) error { return err }

// The calls TestOperations does not cover. Each sends exactly this request.
func TestMoreOperations(t *testing.T) {
	const id, prefix = "a/b c", "/observations/a%2Fb%20c"
	observation := observationJSON(nil)
	ctx := t.Context()
	for _, test := range []struct {
		call, query, body string
		status            int
		answer            string
		takesKey          bool // an idempotency key
		do                func(c *Client) error
	}{
		{"PATCH " + prefix, "", `{"version":7}`, 200, observation, false, func(c *Client) error {
			return result(c.UpdateDraft(ctx, id, DraftUpdateRequest{Version: 7}))
		}},
		{"POST " + prefix + "/submit", "", `{"version":7}`, 200, observation, true, func(c *Client) error {
			return result(c.SubmitDraft(ctx, id, SubmitRequest{Version: 7}, ""))
		}},
		{"POST " + prefix + "/submit", "", `{}`, 200, observation, true, func(c *Client) error {
			return result(c.SubmitDraft(ctx, id, SubmitRequest{}, ""))
		}},
		{"POST " + prefix + "/validation/runs", "", "", 202, checksAnswer, false, func(c *Client) error {
			return result(c.RunChecks(ctx, id))
		}},
		{"POST " + prefix + "/validation/findings/f%2F1/dismiss", "", `{"note":"why"}`, 200, checksAnswer, false, func(c *Client) error {
			return result(c.DismissFinding(ctx, id, "f/1", "why"))
		}},
		{"DELETE " + prefix + "/validation/findings/f1/dismiss", "", "", 200, checksAnswer, false, func(c *Client) error {
			return result(c.UndoDismissal(ctx, id, "f1"))
		}},
		{"POST /observations/check", "", `{"asteroid_name":"1999 RM158","star_id":"326-152286","observed_date":"2026-09-26"}`, 200,
			`{"found":"none"}`, false, func(c *Client) error {
				return result(c.CheckObservation(ctx, CheckRequest{AsteroidName: "1999 RM158", StarID: "326-152286", ObservedDate: "2026-09-26"}))
			}},
		{"POST /observations/check", "", `{"asteroid_id":"33777","asteroid_name":"a","star_catalog":"UCAC4","star_id":"s","observed_date":"d","station":"2"}`, 200,
			`{"found":"none"}`, false, func(c *Client) error {
				return result(c.CheckObservation(ctx, CheckRequest{"33777", "a", "UCAC4", "s", "d", "2"}))
			}},
		{"GET " + prefix + "/files", "", "", 200, `{"observation_id":"o","files":[],"expires_in":1}`, false, func(c *Client) error {
			return result(c.ListObservationFiles(ctx, id))
		}},
		{"GET /observations", "", "", 200, `{"items":[]}`, false, func(c *Client) error {
			return result(c.ListObservations(ctx, ObservationFilter{}))
		}},
		{"GET /observations", "observer_names=A+%26+B&observer_names=C&result_type=POS&result_type=NEG&ungrouped_only=true&limit=5&cursor=c%3D", "", 200,
			`{"items":[]}`, false, func(c *Client) error {
				return result(c.ListObservations(ctx, ObservationFilter{
					ObserverNames: []string{"A & B", "C"}, ResultType: []string{"POS", "NEG"}, UngroupedOnly: true, Limit: 5, Cursor: "c=",
				}))
			}},
		// The API splits status at commas, and repeats the other lists.
		{"GET /events", "status=REVIEWED%2CCOMPLETE&observer_names=A&observer_names=B&assigned_reviewer_id=1&assigned_reviewer_id=2", "", 200,
			`{"items":[]}`, false, func(c *Client) error {
				return result(c.ListEvents(ctx, EventFilter{
					Status: []string{"REVIEWED", "COMPLETE"}, ObserverNames: []string{"A", "B"}, AssignedReviewerID: []string{"1", "2"},
				}))
			}},
		{"GET /events/e%2F1", "", "", 200, `{"event_id":"e","status":"COMPLETE"}`, false, func(c *Client) error {
			return result(c.GetEvent(ctx, "e/1"))
		}},
		{"GET /events/e%2F1/files", "", "", 200, `{"event_id":"e","files":[],"expires_in":1}`, false, func(c *Client) error {
			return result(c.ListEventFiles(ctx, "e/1"))
		}},
	} {
		t.Run(test.call+"?"+test.query, func(t *testing.T) {
			hub := serveAnswers(t, answer{status: 503}, answer{status: test.status, body: test.answer})
			c, _ := newTestClient(t, hub.URL)
			if err := test.do(c); err != nil {
				t.Fatal(err)
			}
			requests := hub.requests()
			if len(requests) != 2 {
				t.Fatalf("made %d attempts, want 2", len(requests))
			}
			want, _ := url.ParseQuery(test.query)
			for _, r := range requests {
				if got, err := url.ParseQuery(r.Query); err != nil || !reflect.DeepEqual(got, want) {
					t.Errorf("query = %s, want %s", r.Query, test.query)
				}
				if r.call() != test.call || string(r.Body) != test.body {
					t.Errorf("sent %s %s, want %s %s", r.call(), r.Body, test.call, test.body)
				}
				key := r.Header.Get("Idempotency-Key")
				if uuid4.MatchString(key) != test.takesKey || key != requests[0].Header.Get("Idempotency-Key") {
					t.Errorf("Idempotency-Key = %q", key)
				}
				if r.Header.Get("X-API-Key") != testKey || r.Header.Get("OW-ApiKey") != "" {
					t.Errorf("headers = %v", r.Header)
				}
			}

			keyless := serveAnswers(t, answer{status: test.status, body: test.answer})
			c, err := NewWithoutKey(WithBaseURL(keyless.URL))
			if err != nil {
				t.Fatal(err)
			}
			if e := wantError(t, test.do(c), CodeMissingAPIKey); e.Kind() != KindAuth || len(keyless.requests()) != 0 {
				t.Errorf("without a key: kind %v after %d requests", e.Kind(), len(keyless.requests()))
			}
		})
	}
}

func TestWorkflowsWithoutKey(t *testing.T) {
	hub := serveAnswers(t, answer{status: 200, body: "{}"})
	c, err := NewWithoutKey(WithBaseURL(hub.URL))
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	report := File{Slot: SlotReport, Path: writeFile(t, "a.xlsx", "report")}
	var iterErr error
	for _, iterErr = range c.Events(ctx, EventFilter{}) {
	}
	for name, err := range map[string]error{
		"SubmitFiles":   result(c.SubmitFiles(ctx, []File{report}, SubmitOptions{})),
		"ReplaceFile":   result(c.ReplaceFile(ctx, "o", report)),
		"DownloadFiles": result(c.DownloadFiles(ctx, SourceEvent, "e", t.TempDir(), DownloadOptions{})),
		"WaitForChecks": result(c.WaitForChecks(ctx, "o", 0, nil)),
		"DeleteDraft":   c.DeleteDraft(ctx, "o"),
		"Events":        iterErr,
	} {
		t.Run(name, func(t *testing.T) { wantError(t, err, CodeMissingAPIKey) })
	}
	if n := len(hub.requests()); n != 0 {
		t.Errorf("%d requests were sent", n)
	}
}

func TestDraftUpdateRequest(t *testing.T) {
	for _, test := range []struct {
		name    string
		request DraftUpdateRequest
		want    string
	}{
		{"nothing", DraftUpdateRequest{Version: 7}, `{"version":7}`},
		{"link", DraftUpdateRequest{Version: 7, OWCLinkChoice: "pasted", OWCEvent: "https://x/?a=1&b=2"},
			`{"version":7,"owc_link_choice":"pasted","owc_event":"https://x/?a=1&b=2"}`},
		{"sign-up", DraftUpdateRequest{Version: 7, OWCSignupChoice: "picked", OWCSignupRef: "r"},
			`{"version":7,"owc_signup_choice":"picked","owc_signup_ref":"r"}`},
		{"empty and false are sent", DraftUpdateRequest{
			Version: 7, Comments: pointer(""), OWCComment: pointer(""), ConfirmUnnumberedAsteroidID: pointer(false), BypassRequiredFiles: pointer(false),
		}, `{"version":7,"comments":"","owc_comment":"","confirm_unnumbered_asteroid_id":false,"bypass_required_files":false}`},
		{"null", DraftUpdateRequest{Version: 7, Comments: pointer("a <b>"), Clear: []string{"owc_comment", "owc_signup_choice"}},
			`{"version":7,"comments":"a <b>","owc_comment":null,"owc_signup_choice":null}`},
		{"null replaces a value", DraftUpdateRequest{Version: 1 << 40, OWCComment: pointer("a"), Clear: []string{"owc_comment"}},
			`{"version":1099511627776,"owc_comment":null}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			hub := serveAnswers(t, answer{status: 200, body: observationJSON(nil)})
			c, _ := newTestClient(t, hub.URL)
			if _, err := c.UpdateDraft(t.Context(), "obs-1", test.request); err != nil {
				t.Fatal(err)
			}
			var got, want map[string]any
			body := hub.requests()[0].Body
			if err := json.Unmarshal(body, &got); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(test.want), &want); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("sent %s, want %s", body, test.want)
			}
		})
	}

	hub := serveAnswers(t, problem(409, "stale_version"))
	c, _ := newTestClient(t, hub.URL)
	wantError(t, result(c.UpdateDraft(t.Context(), "obs-1", DraftUpdateRequest{Version: 7})), "stale_version")
	if n := len(hub.requests()); n != 1 {
		t.Errorf("a stale version was sent %d times", n)
	}
}

func TestIterate(t *testing.T) {
	// Pages a, then b, which is empty but not the last, then c.
	hub := serve(t, func(w http.ResponseWriter, r *http.Request, _ recorded) {
		item := func(id string) string {
			if strings.HasSuffix(r.URL.Path, "/events") {
				return `{"event_id":"` + id + `","status":"x"}`
			}
			return observationJSON(map[string]any{"observation_id": id})
		}
		switch r.URL.Query().Get("cursor") {
		case "":
			fmt.Fprintf(w, `{"items":[%s,%s],"next_cursor":"b&"}`, item("1"), item("2"))
		case "b&":
			fmt.Fprint(w, `{"items":[],"next_cursor":"c"}`)
		case "c":
			fmt.Fprintf(w, `{"items":[%s],"next_cursor":null}`, item("3"))
		default:
			problem(422, "validation_error").write(w)
		}
	})
	c, _ := newTestClient(t, hub.URL)
	// Each returns the ids up to the one to stop at.
	observations := func(cursor, stop string) (ids []string, err error) {
		seq := c.Observations(t.Context(), ObservationFilter{AsteroidID: "7", Cursor: cursor})
		for range 2 { // the sequence can be used again, from the start
			ids = nil
			for o, err := range seq {
				if err != nil {
					return ids, err
				}
				if ids = append(ids, o.ObservationID); o.ObservationID == stop {
					break
				}
			}
		}
		return ids, nil
	}
	events := func(cursor, stop string) (ids []string, err error) {
		seq := c.Events(t.Context(), EventFilter{AsteroidID: "7", Cursor: cursor})
		for range 2 {
			ids = nil
			for e, err := range seq {
				if err != nil {
					return ids, err
				}
				if ids = append(ids, e.EventID); e.EventID == stop {
					break
				}
			}
		}
		return ids, nil
	}
	for name, iterate := range map[string]func(cursor, stop string) ([]string, error){"observations": observations, "events": events} {
		for _, test := range []struct {
			cursor, stop string
			ids          []string
			requests     int
			code         string
		}{
			{"", "", []string{"1", "2", "3"}, 6, ""},
			{"c", "", []string{"3"}, 2, ""},
			{"", "1", []string{"1"}, 2, ""},
			{"", "2", []string{"1", "2"}, 2, ""}, // no page is fetched ahead
			{"bad", "", nil, 1, "validation_error"},
		} {
			t.Run(fmt.Sprintf("%s from %q to %q", name, test.cursor, test.stop), func(t *testing.T) {
				before := len(hub.requests())
				ids, err := iterate(test.cursor, test.stop)
				if test.code != "" {
					wantError(t, err, test.code)
				} else if err != nil {
					t.Fatal(err)
				}
				requests := hub.requests()[before:]
				if !slices.Equal(ids, test.ids) || len(requests) != test.requests {
					t.Errorf("got %v in %d requests, want %v in %d", ids, len(requests), test.ids, test.requests)
				}
				for _, r := range requests {
					if !strings.Contains(r.Query, "asteroid_id=7") {
						t.Errorf("a page lost the filter: %s", r.Query)
					}
				}
			})
		}
	}
}

func TestKeyExchange(t *testing.T) {
	ctx := t.Context()
	for _, test := range []struct {
		name, call, body, owKey, answer string
		status                          int
		do                              func(c *Client) (any, error)
	}{
		{"exchange", "POST /key-exchange", `{"client":"gopyote"}`, testOWKey, exchangeAnswer, 200,
			func(c *Client) (any, error) { return c.KeyExchange(ctx, " "+testOWKey+"\r\n", "gopyote") }},
		{"exchange for the default client", "POST /key-exchange", `{}`, testOWKey, exchangeAnswer, 200,
			func(c *Client) (any, error) { return c.KeyExchange(ctx, testOWKey, "") }},
		{"start", "POST /key-exchange/sign-in", `{"client":"gopyote"}`, testOWKey, signInAnswer, 201,
			func(c *Client) (any, error) { return c.KeyExchangeSignInStart(ctx, testOWKey, "gopyote") }},
		{"connect", "POST /key-exchange/connect", `{"client":"gopyote"}`, "", connectAnswer, 201,
			func(c *Client) (any, error) { return c.KeyExchangeConnectStart(ctx, "gopyote") }},
		{"collect", "POST /key-exchange/sign-in/r%2F1/collect", `{"collect_code":"` + testCollect + `"}`, "", exchangeAnswer, 200,
			func(c *Client) (any, error) { return c.KeyExchangeSignInCollect(ctx, "r/1", testCollect) }},
	} {
		// A client that has a key does not send it either.
		for _, options := range []string{"without key", "with key"} {
			t.Run(test.name+" "+options, func(t *testing.T) {
				hub := serveAnswers(t, answer{status: 503}, answer{status: test.status, body: test.answer},
					answer{status: 403, body: `{"code":"refused","message":"No."}`}, answer{status: 200, body: "{}"},
					answer{status: 200, body: "["})
				c, slept := newTestClient(t, hub.URL)
				if options == "without key" {
					c.apiKey = ""
				}
				value, err := test.do(c)
				if err != nil {
					t.Fatal(err)
				}
				if len(*slept) != 1 {
					t.Errorf("slept %v, want one retry", *slept)
				}
				_, refused := test.do(c)
				wantError(t, refused, "refused")
				_, incomplete := test.do(c)
				wantError(t, incomplete, CodeInvalidResponse)
				_, invalid := test.do(c)
				wantError(t, invalid, CodeInvalidResponse)

				for _, r := range hub.requests() {
					if r.call() != test.call || string(r.Body) != test.body || r.Query != "" {
						t.Errorf("sent %s?%s %s, want %s %s", r.call(), r.Query, r.Body, test.call, test.body)
					}
					_, hubKey := r.Header["X-Api-Key"]
					ow, owSent := r.Header["Ow-Apikey"]
					if hubKey || owSent != (test.owKey != "") || owSent && !slices.Equal(ow, []string{test.owKey}) {
						t.Errorf("headers = %v", r.Header)
					}
				}
				wantNoSecrets(t, value, reflect.ValueOf(value).Elem().Interface(), []any{value}, struct{ V any }{value},
					refused, incomplete, invalid)
			})
		}
	}
}

// The user approves only if the browser shows the same code, so a program cannot
// go on without it.
func TestConnectNeedsUserCode(t *testing.T) {
	hub := serveAnswers(t, answer{status: 201, body: connectAnswer},
		answer{status: 201, body: strings.Replace(connectAnswer, "BCDF-GHJK", "", 1)})
	c, _ := newTestClient(t, hub.URL)
	started, err := c.KeyExchangeConnectStart(t.Context(), "gopyote")
	if err != nil {
		t.Fatal(err)
	}
	if started.UserCode != "BCDF-GHJK" || started.CollectCode != testCollect || started.Interval != 5 {
		t.Error("the answer was not read in full")
	}
	_, err = c.KeyExchangeConnectStart(t.Context(), "gopyote")
	if e := wantError(t, err, CodeInvalidResponse); !reflect.DeepEqual(e.Details["fields"], []string{"user_code"}) {
		t.Errorf("fields = %v", e.Details["fields"])
	}
}

// Conventions, section 5: the string form of a model hides its secrets.
func TestCollectRequestHidesCode(t *testing.T) {
	wantNoSecrets(t, CollectRequest{CollectCode: testCollect}, &CollectRequest{CollectCode: testCollect})
}

func wantNoSecrets(t *testing.T, values ...any) {
	t.Helper()
	for _, value := range values {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
			text := fmt.Sprintf(verb, value)
			for _, secret := range []string{testSecret, testOWKey, testCollect} {
				if strings.Contains(text, secret) {
					t.Errorf("%s of %T shows a secret: %s", verb, value, text)
				}
			}
		}
	}
}

func TestKeyExchangeRefusesBadKeys(t *testing.T) {
	hub := serveAnswers(t, answer{status: 200, body: exchangeAnswer})
	c, err := NewWithoutKey(WithBaseURL(hub.URL))
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"", " \n", "a " + testOWKey, "a\n" + testOWKey, testOWKey + "é", testOWKey + "\x7f_"} {
		for _, err := range []error{
			result(c.KeyExchange(t.Context(), key, "")),
			result(c.KeyExchangeSignInStart(t.Context(), key, "")),
		} {
			e := wantError(t, err, CodeInvalidConfig)
			if e.Details["field"] != "ow_api_key" || e.Hint == "" {
				t.Errorf("%q: error = %+v", key, e)
			}
			wantNoSecrets(t, err, e.Details)
		}
	}
	for _, id := range []string{"", ".", ".."} {
		wantError(t, result(c.KeyExchangeSignInCollect(t.Context(), id, testCollect)), CodeUsageError)
	}
	if n := len(hub.requests()); n != 0 {
		t.Errorf("%d requests were sent", n)
	}
}

func TestNewWithoutKeyChecksOptions(t *testing.T) {
	for _, option := range []Option{WithBaseURL("http://example.org"), WithUserAgent("a\nb")} {
		_, err := NewWithoutKey(option)
		wantError(t, err, CodeInvalidConfig)
	}
}

// Conventions, section 10: an answer without the fields the schema requires is
// invalid_response. A listing read as empty would look like a finished download.
func TestListingsRequireTheirFields(t *testing.T) {
	ctx := context.Background()
	for name, do := range map[string]func(c *Client) error{
		"observation files": func(c *Client) error { return result(c.ListObservationFiles(ctx, "o")) },
		"event files":       func(c *Client) error { return result(c.ListEventFiles(ctx, "e")) },
		"event":             func(c *Client) error { return result(c.GetEvent(ctx, "e")) },
		"checks":            func(c *Client) error { return result(c.RunChecks(ctx, "o")) },
		"check":             func(c *Client) error { return result(c.CheckObservation(ctx, CheckRequest{})) },
	} {
		t.Run(name, func(t *testing.T) {
			hub := serveAnswers(t, answer{status: 200, body: "{}"})
			c, _ := newTestClient(t, hub.URL)
			wantError(t, do(c), CodeInvalidResponse)
		})
	}
}
