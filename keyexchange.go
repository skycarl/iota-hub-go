package iotahub

import (
	"context"
	"net/http"
)

// The calls in this file run before the caller has a Hub key: they are how a
// program that knows the user's OccultWatcher key gets one. Make their client
// with [NewWithoutKey]. The client argument is the id the Hub knows your
// application by; ask the Hub to register one. The Hub takes "" to mean
// "tangra".

// KeyExchange trades the user's OccultWatcher key for a Hub key. The error code
// no_matching_account means [Client.KeyExchangeSignInStart] is needed.
func (c *Client) KeyExchange(ctx context.Context, owAPIKey, client string) (*KeyExchangeResult, error) {
	return exchange[KeyExchangeResult](ctx, c, "/key-exchange", owAPIKey, client)
}

// KeyExchangeSignInStart starts a sign-in the user approves in a browser, at
// the VerificationURL of the result.
func (c *Client) KeyExchangeSignInStart(ctx context.Context, owAPIKey, client string) (*SignInStarted, error) {
	return exchange[SignInStarted](ctx, c, "/key-exchange/sign-in", owAPIKey, client)
}

// KeyExchangeSignInCollect returns the key of an approved sign-in, once. The
// error code sign_in_pending means the user has not approved it yet: call
// again after the Interval of the sign-in.
func (c *Client) KeyExchangeSignInCollect(ctx context.Context, requestID, collectCode string) (*KeyExchangeResult, error) {
	return send[KeyExchangeResult](ctx, c, apiCall{
		method: http.MethodPost, path: apiPath("key-exchange", "sign-in", requestID, "collect"),
		withoutKey: true, in: CollectRequest{CollectCode: collectCode},
	})
}

func exchange[T any](ctx context.Context, c *Client, path, owAPIKey, client string) (*T, error) {
	key, err := cleanKey(owAPIKey, "ow_api_key", "Copy the OccultWatcher API key again, as one line.")
	if err != nil {
		return nil, err
	}
	return send[T](ctx, c, apiCall{
		method: http.MethodPost, path: path, withoutKey: true, owAPIKey: key,
		in: KeyExchangeRequest{Client: client},
	})
}

// KeyExchangeRequest names the application asking for a key.
type KeyExchangeRequest struct {
	Client string `json:"client,omitempty"`
}

// KeyExchangeResult is a Hub API key issued for an OccultWatcher identity.
// The key is shown only in this response. It replaces any key issued to the
// same Hub account for the same application by an earlier exchange, expires
// after 90 days, and is limited to observer actions.
type KeyExchangeResult struct {
	// Send this in the X-API-Key header on every other call.
	APIKey string `json:"api_key"`
	// The key's id, shown on /developers/keys.
	KeyID string `json:"key_id"`
	// ISO 8601 UTC expiry.
	ExpiresAt string `json:"expires_at"`
	// Always observations:write and read.
	Scopes  []string           `json:"scopes"`
	Account KeyExchangeAccount `json:"account"`
	// The application the key was issued to (e.g. tangra)
	Client string `json:"client"`
}

// String describes the result without its API key.
func (r KeyExchangeResult) String() string {
	return "iotahub.KeyExchangeResult(key " + r.KeyID + ")"
}

// GoString describes the result without its API key.
func (r KeyExchangeResult) GoString() string { return r.String() }

// KeyExchangeAccount is the Hub account an exchanged key belongs to.
type KeyExchangeAccount struct {
	// The Hub account's email address.
	Email string `json:"email"`
	// The Hub account's display name, when set.
	DisplayName string `json:"display_name"`
}

// SignInStarted is a browser sign-in, started because no Hub account matched
// automatically. Open verification_url in the user's browser, then poll POST
// /public/v1/key-exchange/sign-in/{request_id}/collect with collect_code
// every interval seconds until it answers 200.
type SignInStarted struct {
	// Identifies the sign-in.
	RequestID string `json:"request_id"`
	// Secret for the collect call. Keep it out of URLs and logs; the browser page
	// never sees it.
	CollectCode string `json:"collect_code"`
	// Hub page where the user signs in and approves.
	VerificationURL string `json:"verification_url"`
	// ISO 8601 UTC; void after this.
	ExpiresAt string `json:"expires_at"`
	// Seconds until expires_at.
	ExpiresIn int `json:"expires_in"`
	// Seconds to wait between collect calls.
	Interval int `json:"interval"`
	// The application the sign-in is for (e.g. tangra); the approval page names
	// it.
	Client string `json:"client"`
}

// String describes the sign-in without its collect code.
func (s SignInStarted) String() string {
	return "iotahub.SignInStarted(" + s.RequestID + ")"
}

// GoString describes the sign-in without its collect code.
func (s SignInStarted) GoString() string { return s.String() }

// CollectRequest is the body of [Client.KeyExchangeSignInCollect].
type CollectRequest struct {
	CollectCode string `json:"collect_code"`
}

// String hides the collect code.
func (r CollectRequest) String() string { return "iotahub.CollectRequest" }

// GoString hides the collect code.
func (r CollectRequest) GoString() string { return r.String() }
