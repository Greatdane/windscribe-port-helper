// Package gluetun implements portforward.TorrentClient against the Gluetun
// control server, authenticated with an API key.
package gluetun

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
)

const (
	requestTimeout = 60 * time.Second
	tunnelTimeout  = 60 * time.Second
	startAttempts  = 5
)

// Variables so that tests do not have to wait.
var (
	startDelay  = 2 * time.Second
	settleDelay = 3 * time.Second
)

// Client manages the port forwarded by a Gluetun VPN container.
type Client struct {
	baseURL string
	apiKey  string
	restart *Restarter
	http    *http.Client
}

// Restarter remembers which port the current VPN connection was made for. A connection
// only needs restarting when Windscribe assigned another port, not when gluetun
// lost the port because the VPN reconnected on its own.
type Restarter struct {
	Enabled bool
	port    int
}

// New connects to the Gluetun control server at baseURL using apiKey,
// verifying reachability and authentication up front. When restart is enabled,
// the VPN connection is restarted once for every newly assigned port.
func New(ctx context.Context, baseURL, apiKey string, restart *Restarter) (*Client, error) {
	c := &Client{
		baseURL: strings.TrimSuffix(baseURL, "/"),
		apiKey:  apiKey,
		restart: restart,
		http: &http.Client{
			Timeout: requestTimeout,
			// Never forward credentials to wherever a redirect points.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}

	if _, err := c.getPort(ctx); err != nil {
		return nil, fmt.Errorf("connect to gluetun: %v", err)
	}
	return c, nil
}

// Name identifies the client in log messages.
func (c *Client) Name() string { return "gluetun" }

// GetPort returns the port currently forwarded by Gluetun.
func (c *Client) GetPort() (int, error) {
	return c.getPort(context.Background())
}

// SetPort restarts the VPN connection when needed and then overrides Gluetun's
// forwarded ports with just port.
func (c *Client) SetPort(port int) error {
	if c.restart.Enabled && c.restart.port != port {
		log.Printf("Reconnecting the VPN for port %d", port)
		if err := c.restartVPN(context.Background()); err != nil {
			return fmt.Errorf("restart vpn: %v", err)
		}
		c.restart.port = port
		// Gluetun clears the forwarded ports when it finishes bringing the
		// tunnel up, so setting the port any earlier would be pointless.
		if err := c.waitTunnelUp(context.Background(), tunnelTimeout); err != nil {
			return err
		}
	}

	body, err := json.Marshal(map[string]any{"ports": []int{port}})
	if err != nil {
		return err
	}
	_, err = c.request(context.Background(), http.MethodPut, "/v1/portforward", body)
	return err
}

// restartVPN stops and starts the VPN through the control server so that a
// changed forwarded port takes effect on a fresh connection. Once stopping was
// attempted it always tries to start the VPN again, even if stopping seemed to
// fail, because the VPN may have been stopped regardless.
func (c *Client) restartVPN(ctx context.Context) error {
	stopErr := c.setVPNStatus(ctx, "stopped")

	var startErr error
	for range startAttempts {
		// Give gluetun a moment to fully stop, or to recover from an error.
		time.Sleep(startDelay)
		if startErr = c.setVPNStatus(ctx, "running"); startErr == nil {
			break
		}
		log.Printf("ERROR: could not start the VPN again: %v", startErr)
	}
	return errors.Join(stopErr, startErr)
}

func (c *Client) setVPNStatus(ctx context.Context, status string) error {
	body, err := json.Marshal(map[string]string{"status": status})
	if err != nil {
		return err
	}
	if _, err := c.request(ctx, http.MethodPut, "/v1/vpn/status", body); err != nil {
		return fmt.Errorf("set vpn status to %s: %v", status, err)
	}
	return nil
}

// waitTunnelUp polls the public IP, which gluetun clears on disconnect and
// fills in just before restarting its port forwarding service, then waits a
// little longer for that restart to finish.
func (c *Client) waitTunnelUp(ctx context.Context, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	for {
		var res struct {
			PublicIP string `json:"public_ip"`
		}
		if err := c.get(ctx, "/v1/publicip/ip", &res); err == nil && res.PublicIP != "" {
			break
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait for vpn tunnel: %v", ctx.Err())
		case <-time.After(time.Second):
		}
	}

	time.Sleep(settleDelay)
	return nil
}

func (c *Client) getPort(ctx context.Context) (int, error) {
	var res struct {
		Port int `json:"port"`
	}
	if err := c.get(ctx, "/v1/portforward", &res); err != nil {
		return 0, err
	}
	if res.Port != 0 {
		c.restart.port = res.Port
	}
	return res.Port, nil
}

func (c *Client) get(ctx context.Context, path string, out any) error {
	body, err := c.request(ctx, http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	return json.Unmarshal(body, out)
}

func (c *Client) request(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-API-Key", c.apiKey)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized {
		return nil, errors.New("authentication failed (401), check GLUETUN_API_KEY")
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, fmt.Errorf("gluetun returned status %d for %s: %s", resp.StatusCode, path, strings.TrimSpace(string(data)))
	}

	return io.ReadAll(resp.Body)
}
