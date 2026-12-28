package iotahub

import (
	"context"
	"net/http"
)

// KeyExchange trades the user's OccultWatcher key for a Hub key. A program that
// does not have that key calls [Client.KeyExchangeConnectStart] instead. The
// error code no_matching_account means [Client.KeyExchangeSignInStart] is
// needed.
//
// The client argument is the id the Hub registered for your application. The
// Hub takes "" to mean "tangra", and answers unknown_client for an id it does
// not know.
func (c *Client) KeyExchange(ctx context.Context, owAPIKey, client string) (*KeyExchangeResult, error) {
	return exchange[KeyExchangeResult](ctx, c, "/key-exchange", owAPIKey, client)
}

// KeyExchangeSignInStart starts a sign-in the user approves in a browser, at
// the VerificationURL of the result. Then get the key with
// [Client.KeyExchangeSignInCollect]. The arguments are those of
// [Client.KeyExchange].
func (c *Client) KeyExchangeSignInStart(ctx context.Context, owAPIKey, client string) (*SignInStarted, error) {
	return exchange[SignInStarted](ctx, c, "/key-exchange/sign-in", owAPIKey, client)
}

// KeyExchangeConnectStart starts a connection for a program that does not have
// the user's OccultWatcher key. Show the UserCode of the result and open its
// VerificationURL in a browser, where the user compares the code and approves.
// Then get the key with [Client.KeyExchangeSignInCollect], within 2 minutes of
// the approval.
//
// The client argument is the id the Hub registered for your application. It is
// required; the Hub answers unknown_client for an id it does not know.
//
// Each connection has its own key, so a user can connect your application on
// several computers. An account keeps up to 10 connections per application; one
// more removes the oldest. When a call answers expired_api_key or
// unknown_api_key, connect again.
func (c *Client) KeyExchangeConnectStart(ctx context.Context, client string) (*ConnectStarted, error) {
	return send[ConnectStarted](ctx, c, apiCall{
		method: http.MethodPost, path: "/key-exchange/connect", withoutKey: true,
		in: ConnectRequest{Client: client},
	})
}

// KeyExchangeSignInCollect returns the key of an approved sign-in or
// connection, once. The error code sign_in_pending means the user has not
// approved it yet: call again after its Interval. The code sign_in_expired
// means it expired or was already collected: start a new one.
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

// ConnectRequest names the application asking to be connected.
type ConnectRequest struct {
	Client string `json:"client"`
}

// KeyExchangeResult is a Hub API key issued by the exchange, a sign-in or a
// connection. The key is shown only in this response, expires after 90 days,
// and is limited to observer actions. A key issued for an OccultWatcher
// identity replaces the one an earlier exchange issued to the same Hub account
// for the same application; a connection's key does not.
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

// ConnectStarted is a browser connection, started without an OccultWatcher key.
// The page at the VerificationURL shows the same UserCode, and the user approves
// only if the two match.
type ConnectStarted struct {
	// Identifies the connection.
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
	// The application the connection is for (e.g. gopyote); the approval page
	// names it.
	Client string `json:"client"`
	// Show this to the user; the approval page shows it too.
	UserCode string `json:"user_code"`
}

// String describes the connection without its collect code.
func (s ConnectStarted) String() string {
	return "iotahub.ConnectStarted(" + s.RequestID + ")"
}

// GoString describes the connection without its collect code.
func (s ConnectStarted) GoString() string { return s.String() }

// CollectRequest is the body of [Client.KeyExchangeSignInCollect].
type CollectRequest struct {
	CollectCode string `json:"collect_code"`
}

// String hides the collect code.
func (r CollectRequest) String() string { return "iotahub.CollectRequest" }

// GoString hides the collect code.
func (r CollectRequest) GoString() string { return r.String() }
