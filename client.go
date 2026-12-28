package iotahub

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultBaseURL is the production API.
const DefaultBaseURL = "https://api.iota-hub.com"

const defaultUserAgent = "iota-hub-go/" + Version

// Client calls the IOTA Hub public API with one API key. It is safe for
// concurrent use.
type Client struct {
	apiKey       string
	baseURL      string
	userAgent    string
	http         *http.Client
	sleep        func(context.Context, time.Duration) error
	stallTimeout time.Duration
}

// Option changes how [New] sets up a Client.
type Option func(*Client)

// WithBaseURL uses another IOTA Hub deployment. The URL must be https, except
// for one on the local machine.
func WithBaseURL(baseURL string) Option {
	return func(c *Client) { c.baseURL = baseURL }
}

// WithUserAgent identifies your application, for example "GoPyOTE/1.4.0".
func WithUserAgent(userAgent string) Option {
	return func(c *Client) { c.userAgent = userAgent }
}

// WithHTTPClient sends requests through a copy of httpClient, for example one
// that uses a proxy. Its Timeout applies to uploads and downloads too, so leave
// it unset or long. Redirects are never followed.
func WithHTTPClient(httpClient *http.Client) Option {
	return func(c *Client) {
		if httpClient != nil {
			c.http = httpClient
		}
	}
}

// New returns a client for the given API key. Observers create keys in the
// web app.
func New(apiKey string, options ...Option) (*Client, error) {
	key, err := cleanKey(apiKey, "api_key", "Copy the key again from the API keys page, as one line.")
	if err != nil {
		return nil, err
	}
	c, err := NewWithoutKey(options...)
	if err != nil {
		return nil, err
	}
	c.apiKey = key
	return c, nil
}

// NewWithoutKey returns a client for a program that has no API key yet. It can
// only make the calls that get one: [Client.KeyExchange] with the user's
// OccultWatcher key or [Client.KeyExchangeConnectStart] without it, and the
// calls that follow them. Every other call needs [New].
func NewWithoutKey(options ...Option) (*Client, error) {
	c := &Client{
		baseURL:      DefaultBaseURL,
		userAgent:    defaultUserAgent,
		http:         http.DefaultClient,
		sleep:        sleep,
		stallTimeout: uploadStallTimeout,
	}
	for _, option := range options {
		option(c)
	}

	// Go forwards custom headers such as X-API-Key when it follows a
	// redirect, even to another host.
	httpClient := *c.http
	httpClient.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	c.http = &httpClient

	var err error
	if c.baseURL, err = cleanBaseURL(c.baseURL); err != nil {
		return nil, err
	}
	if c.userAgent = strings.TrimSpace(c.userAgent); c.userAgent == "" {
		c.userAgent = defaultUserAgent
	}
	for _, r := range c.userAgent {
		if r < ' ' || r > '~' {
			return nil, newError(CodeInvalidConfig,
				"The user agent contains a control character or a non-ASCII character, so it cannot be sent.",
				"Use a plain name and version.", map[string]any{"field": "user_agent"})
		}
	}
	return c, nil
}

// String describes the client without its API key. The receiver is a value, so
// that printing a copied Client hides the key too.
func (c Client) String() string { return "iotahub.Client(" + c.baseURL + ")" }

// GoString describes the client without its API key.
func (c Client) GoString() string { return c.String() }

func missingKey() *Error {
	return newError(CodeMissingAPIKey, "No IOTA Hub API key was given.",
		"Create a key on the API keys page of IOTA Hub.", nil)
}

// cleanKey returns a key that can be sent as a header, or an error that does
// not quote it.
func cleanKey(value, field, hint string) (string, error) {
	key := strings.TrimSpace(value)
	if key == "" {
		if field == "api_key" {
			return "", missingKey()
		}
		return "", newError(CodeInvalidConfig, "No OccultWatcher API key was given.", hint,
			map[string]any{"field": field})
	}
	for _, r := range key {
		if r < '!' || r > '~' {
			return "", newError(CodeInvalidConfig,
				"The API key contains a space, a control character or a non-ASCII character, so it cannot be sent.",
				hint, map[string]any{"field": field})
		}
	}
	return key, nil
}

func cleanBaseURL(baseURL string) (string, error) {
	base := strings.TrimRight(baseURL, "/")
	// The developer page shows the address with the prefix.
	base = strings.TrimRight(strings.TrimSuffix(base, apiPrefix), "/")

	parsed, err := url.Parse(base)
	if err == nil && parsed.Hostname() != "" {
		switch parsed.Scheme {
		case "https":
			return base, nil
		case "http":
			switch parsed.Hostname() {
			case "localhost", "127.0.0.1", "::1":
				return base, nil
			}
		}
	}
	return "", newError(CodeInvalidConfig,
		fmt.Sprintf("Refusing to send the API key to %q: the base URL must be https (plain http is allowed only for localhost).", baseURL),
		"Use the https:// address of the API.",
		map[string]any{"field": "base_url", "base_url": baseURL})
}
