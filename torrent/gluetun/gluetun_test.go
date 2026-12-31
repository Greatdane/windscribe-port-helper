package gluetun

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

type fakeServer struct {
	port        int
	statuses    []string
	failStopped bool
	failRunning bool
}

func (f *fakeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method + " " + r.URL.Path {
	case "GET /v1/portforward":
		json.NewEncoder(w).Encode(map[string]int{"port": f.port})
	case "PUT /v1/portforward":
		var body struct{ Ports []int }
		json.NewDecoder(r.Body).Decode(&body)
		f.port = body.Ports[0]
	case "PUT /v1/vpn/status":
		var body struct{ Status string }
		json.NewDecoder(r.Body).Decode(&body)
		if f.failStopped && body.Status == "stopped" || f.failRunning && body.Status == "running" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		f.statuses = append(f.statuses, body.Status)
		f.port = 0
	case "GET /v1/publicip/ip":
		w.Write([]byte(`{"public_ip":"192.0.2.1"}`))
	}
}

func fast(t *testing.T) {
	start, settle := startDelay, settleDelay
	startDelay, settleDelay = 0, 0
	t.Cleanup(func() { startDelay, settleDelay = start, settle })
}

func TestStartsVPNEvenIfStoppingFailed(t *testing.T) {
	fast(t)
	f := &fakeServer{failStopped: true}
	srv := httptest.NewServer(f)
	defer srv.Close()
	c, err := New(t.Context(), srv.URL, "key", &Restarter{Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetPort(1000); err == nil || len(f.statuses) != 1 || f.statuses[0] != "running" {
		t.Fatalf("err %v, statuses %v", err, f.statuses)
	}
}

func TestNoRestartWhenPortWasSetBeforeStartup(t *testing.T) {
	fast(t)
	f := &fakeServer{port: 1000}
	srv := httptest.NewServer(f)
	defer srv.Close()
	c, err := New(t.Context(), srv.URL, "key", &Restarter{Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	f.port = 0
	if err := c.SetPort(1000); err != nil || f.port != 1000 || len(f.statuses) != 0 {
		t.Fatalf("err %v, port %d, statuses %v", err, f.port, f.statuses)
	}
}

func TestKeyIsNotSentToRedirectTarget(t *testing.T) {
	reached := false
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	defer other.Close()
	srv := httptest.NewServer(http.RedirectHandler(other.URL, http.StatusFound))
	defer srv.Close()
	if _, err := New(t.Context(), srv.URL, "key", &Restarter{}); err == nil || reached {
		t.Fatalf("err %v, reached %v", err, reached)
	}
}

func TestRestartsOncePerPort(t *testing.T) {
	fast(t)
	f := &fakeServer{}
	srv := httptest.NewServer(f)
	defer srv.Close()
	restarter := &Restarter{Enabled: true}

	set := func(port int) error {
		t.Helper()
		// A new client each time, as after losing the control server.
		c, err := New(t.Context(), srv.URL, "key", restarter)
		if err != nil {
			t.Fatal(err)
		}
		return c.SetPort(port)
	}

	f.failRunning = true
	if err := set(1000); err == nil {
		t.Fatal("a VPN that could not be started again must be reported")
	}
	f.failRunning, f.statuses = false, nil

	if err := set(1000); err != nil || f.port != 1000 || len(f.statuses) != 2 {
		t.Fatalf("err %v, port %d, statuses %v", err, f.port, f.statuses)
	}
	f.port = 0 // the VPN reconnected on its own
	if err := set(1000); err != nil || f.port != 1000 || len(f.statuses) != 2 {
		t.Fatalf("restarted for a known port: err %v, port %d, statuses %v", err, f.port, f.statuses)
	}
	if err := set(2000); err != nil || f.port != 2000 || len(f.statuses) != 4 {
		t.Fatalf("no restart for a new port: err %v, port %d, statuses %v", err, f.port, f.statuses)
	}
}
