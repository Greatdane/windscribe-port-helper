// Package windscribe is a PortProvider that creates ephemeral port forwardings
// through the Windscribe API.
package windscribe

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"windscribe-ephemeral-port-torrent/portforward"
)

const (
	apiURL    = "https://api.windscribe.com/EphPortForwarding"
	userAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/153.0.0.0 Safari/537.36"
)

// expiryExtension is added to the server-reported start time because the API
// returns the time the port was created rather than when it ends.
const expiryExtension = 7 * 86400

// errCodeInvalidSession is what the API answers when the authHash is unknown,
// for example because the user logged out of the Windscribe app.
const errCodeInvalidSession = 701

// ErrInvalidToken means that the authHash has to be replaced by the user.
var ErrInvalidToken = errors.New("windscribe rejected the token")

// Client talks to the Windscribe API using a long-lived authHash.
type Client struct {
	httpClient *http.Client
	url        string
	authHash   string
	portCache  *portforward.Port
}

// New creates a Client authenticated with the given authHash.
func New(authHash string) *Client {
	return &Client{
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
			// Never forward credentials to wherever a redirect points.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		url:      apiURL,
		authHash: authHash,
	}
}

// epf describes an ephemeral port forward. The API returns numbers when
// creating a port but strings when reading it back, so both are accepted.
type epf struct {
	Ext      flexInt `json:"ext"`
	Internal flexInt `json:"int"`
	StartTS  flexInt `json:"start_ts"`
}

// flexInt is an integer that may be encoded as a JSON number or string.
type flexInt int64

func (f *flexInt) UnmarshalJSON(b []byte) error {
	b = bytes.Trim(b, `"`)
	v, err := strconv.ParseInt(string(b), 10, 64)
	if err != nil {
		return err
	}
	*f = flexInt(v)
	return nil
}

// UpdatePort ensures a forwarded port exists, creating one if needed.
func (c *Client) UpdatePort() (portforward.Port, error) {
	current, err := c.getEphemeralPort()
	if err != nil {
		return portforward.Port{}, err
	}

	if current != nil && current.Ext != current.Internal {
		log.Printf("Windscribe port has different external (%d) and internal (%d) numbers, replacing it", current.Ext, current.Internal)
		if err := c.removeEphemeralPort(int(current.Ext)); err != nil {
			return portforward.Port{}, err
		}
		current = nil
		c.portCache = nil
	}

	if current == nil {
		current, err = c.requestMatchingEphemeralPort()
		if err != nil {
			return portforward.Port{}, err
		}
	}

	if current.Ext < 1 || current.Ext > 65535 {
		return portforward.Port{}, fmt.Errorf("windscribe returned an invalid port: %d", current.Ext)
	}

	port := portforward.Port{
		Port:    int(current.Ext),
		Expires: time.Unix(int64(current.StartTS)+expiryExtension, 0),
	}
	c.portCache = &port
	return port, nil
}

// RenewPort removes the current ephemeral port, if any, and requests a new one.
func (c *Client) RenewPort() (portforward.Port, error) {
	current, err := c.getEphemeralPort()
	if err != nil {
		return portforward.Port{}, err
	}
	if current != nil {
		if err := c.removeEphemeralPort(int(current.Ext)); err != nil {
			return portforward.Port{}, err
		}
		c.portCache = nil
	}
	return c.UpdatePort()
}

// GetPort returns the last known forwarded port, or nil if none is cached.
func (c *Client) GetPort() (*portforward.Port, error) {
	return c.portCache, nil
}

// getEphemeralPort returns the current port forward, or nil if there is none.
func (c *Client) getEphemeralPort() (*epf, error) {
	var raw json.RawMessage
	if err := c.request(http.MethodGet, nil, &raw); err != nil {
		return nil, fmt.Errorf("get port: %w", err)
	}
	// "epf" is false when no port is configured.
	if string(raw) == "false" {
		return nil, nil
	}
	var e epf
	if err := json.Unmarshal(raw, &e); err != nil {
		return nil, fmt.Errorf("decode port: %w", err)
	}
	return &e, nil
}

func (c *Client) removeEphemeralPort(port int) error {
	form := url.Values{"id": {strconv.Itoa(port)}}
	// Only "false" is known to mean that there was nothing to remove.
	var removed json.RawMessage
	if err := c.request(http.MethodDelete, form, &removed); err != nil {
		return fmt.Errorf("remove port: %w", err)
	}

	if string(removed) != "false" {
		log.Printf("Removed old Windscribe port %d", port)
	}
	return nil
}

func (c *Client) requestMatchingEphemeralPort() (*epf, error) {
	var e *epf
	if err := c.request(http.MethodPost, nil, &e); err != nil {
		return nil, fmt.Errorf("request new port: %w", err)
	}
	if e == nil {
		return nil, errors.New("no ephemeral port present after request")
	}

	log.Printf("Got new Windscribe port %d", e.Ext)
	return e, nil
}

// request performs an HTTP request against the EphPortForwarding endpoint,
// sending form as a url-encoded body when non-nil, and decodes the "epf"
// member of the response into out.
func (c *Client) request(method string, form url.Values, out any) error {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequest(method, c.url, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.authHash)
	req.Header.Set("User-Agent", userAgent)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}

	var res struct {
		Data *struct {
			Success int             `json:"success"`
			Epf     json.RawMessage `json:"epf"`
		} `json:"data"`
		ErrorCode    int    `json:"errorCode"`
		ErrorMessage string `json:"errorMessage"`
	}
	if err := json.Unmarshal(respBody, &res); err != nil {
		return fmt.Errorf("%s %s: status %d, decoding response: %v", method, apiURL, resp.StatusCode, err)
	}
	if res.ErrorCode == errCodeInvalidSession {
		return fmt.Errorf("%w: %s", ErrInvalidToken, res.ErrorMessage)
	}
	if res.ErrorCode != 0 || res.Data == nil {
		return fmt.Errorf("%s %s: status %d, error %d: %s", method, apiURL, resp.StatusCode, res.ErrorCode, res.ErrorMessage)
	}
	if res.Data.Success == 0 {
		return fmt.Errorf("%s %s: success = 0", method, apiURL)
	}

	if err := json.Unmarshal(res.Data.Epf, out); err != nil {
		return fmt.Errorf("%s %s: decoding epf: %v", method, apiURL, err)
	}
	return nil
}
