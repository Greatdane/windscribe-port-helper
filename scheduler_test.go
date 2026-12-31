package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"testing"
	"time"

	"windscribe-ephemeral-port-torrent/config"
	"windscribe-ephemeral-port-torrent/portforward"
	"windscribe-ephemeral-port-torrent/windscribe"
)

var start = time.Date(2026, 12, 31, 14, 0, 0, 0, time.UTC)

type fakeProvider struct {
	port              portforward.Port
	err               error
	updates, renewals int
}

func (p *fakeProvider) UpdatePort() (portforward.Port, error) {
	p.updates++
	return p.port, p.err
}

func (p *fakeProvider) RenewPort() (portforward.Port, error) {
	p.renewals++
	if p.err != nil {
		return portforward.Port{}, p.err
	}
	p.port.Port++
	p.port.Expires = p.port.Expires.Add(7 * 24 * time.Hour)
	return p.port, nil
}

func (p *fakeProvider) GetPort() (*portforward.Port, error) { return &p.port, nil }

type fakeClient struct {
	port, sets int
	err        error
}

func (c *fakeClient) Name() string          { return "fake" }
func (c *fakeClient) GetPort() (int, error) { return c.port, c.err }
func (c *fakeClient) SetPort(port int) error {
	c.sets++
	c.port = port
	return nil
}

func setup(cfg config.Config) (*scheduler, *fakeProvider, *fakeClient) {
	cfg.WindscribeRetryDelay = time.Hour
	cfg.WindscribeExtraDelay = time.Minute
	cfg.TorrentRetryDelay = 2 * time.Minute
	p := &fakeProvider{port: portforward.Port{Port: 1000, Expires: start.Add(7 * 24 * time.Hour)}}
	c := &fakeClient{}
	return newScheduler(&cfg, p, []portforward.TorrentClient{c}), p, c
}

func TestLostPortIsRestoredWithoutContactingProvider(t *testing.T) {
	s, p, c := setup(config.Config{CheckInterval: 5 * time.Minute})
	next := s.step(start)
	if c.port != 1000 || !next.Equal(start.Add(5*time.Minute)) {
		t.Fatalf("port %d, next %v", c.port, next)
	}
	c.port = 0 // the VPN reconnected and gluetun forgot the port
	s.step(next)
	if c.port != 1000 || p.updates != 1 {
		t.Fatalf("port %d, provider updates %d", c.port, p.updates)
	}
}

func TestChecksCanBeDisabled(t *testing.T) {
	s, _, _ := setup(config.Config{})
	if next := s.step(start); !next.Equal(start.Add(7*24*time.Hour + time.Minute)) {
		t.Fatalf("next %v", next)
	}
}

func TestUnreachableClientIsRetried(t *testing.T) {
	s, p, c := setup(config.Config{})
	c.err = errors.New("down")
	next := s.step(start)
	if !next.Equal(start.Add(2 * time.Minute)) {
		t.Fatalf("next %v", next)
	}
	c.err = nil
	s.step(next)
	if c.port != 1000 || p.updates != 1 {
		t.Fatalf("port %d, provider updates %d", c.port, p.updates)
	}
}

func TestRenewAtReplacesPortBeforeExpiryAndRetries(t *testing.T) {
	s, p, c := setup(config.Config{RenewAt: &config.TimeOfDay{Hour: 4, Minute: 30}})
	next := s.step(start)
	if want := time.Date(2027, 1, 7, 4, 30, 0, 0, time.UTC); !next.Equal(want) {
		t.Fatalf("next %v, want %v", next, want)
	}
	p.err = errors.New("api down")
	next = s.step(next)
	if p.renewals != 1 || c.port != 1000 {
		t.Fatalf("renewals %d, port %d", p.renewals, c.port)
	}
	p.err = nil
	s.step(next)
	if p.renewals != 2 || c.port != 1001 || s.nextUpdate.Before(next.Add(5*24*time.Hour)) {
		t.Fatalf("renewals %d, port %d, next update %v", p.renewals, c.port, s.nextUpdate)
	}
}

func TestStaleExpiryDoesNotLoop(t *testing.T) {
	s, p, _ := setup(config.Config{})
	p.port.Expires = start.Add(-30 * 24 * time.Hour) // still in the past after renewing
	if next := s.step(start); !next.Equal(start.Add(time.Hour)) || p.renewals != 1 {
		t.Fatalf("next %v, renewals %d", next, p.renewals)
	}
}

func TestExpiredPortIsReplaced(t *testing.T) {
	s, p, c := setup(config.Config{})
	p.port.Expires = start.Add(-time.Hour)
	s.step(start)
	if p.renewals != 1 || c.port != 1001 || !s.nextUpdate.After(start.Add(6*24*time.Hour)) {
		t.Fatalf("renewals %d, port %d, next update %v", p.renewals, c.port, s.nextUpdate)
	}
}

func TestSleepUntilStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if sleepUntil(ctx, time.Now().Add(time.Hour)) || !sleepUntil(t.Context(), time.Now()) {
		t.Fatal("wrong result")
	}
}

func TestNextRenewal(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	at := &config.TimeOfDay{Hour: 4, Minute: 30}
	day := func(d, h, m int) time.Time { return time.Date(2027, 1, d, h, m, 0, 0, loc) }
	for name, tc := range map[string]struct {
		now, expires, want time.Time
		renew              bool
	}{
		"same day":                 {day(1, 12, 0), day(7, 14, 0), day(7, 4, 30), true},
		"previous day":             {day(1, 12, 0), day(7, 3, 0), day(6, 4, 30), true},
		"exactly at expiry":        {day(1, 12, 0), day(7, 4, 30), day(6, 4, 30), true},
		"missed, waits for expiry": {day(7, 5, 0), day(7, 14, 0), day(7, 14, 1), false},
	} {
		got, renew := nextRenewal(tc.now, tc.expires.UTC(), at, time.Minute)
		if !got.Equal(tc.want) || renew != tc.renew {
			t.Errorf("%s: got %v %v, want %v %v", name, got, renew, tc.want, tc.renew)
		}
	}
}

func TestLogSaysWhatToDoAboutARejectedToken(t *testing.T) {
	var out bytes.Buffer
	log.SetOutput(&out)
	defer log.SetOutput(os.Stderr)

	s, p, _ := setup(config.Config{CheckInterval: 5 * time.Minute})
	p.err = fmt.Errorf("get port: %w: Session is invalid", windscribe.ErrInvalidToken)
	s.step(start)
	for _, want := range []string{"ERROR: ", "WINDSCRIBE_AUTH_HASH", "port 1000 works until Thu 7 Jan 14:00 UTC"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("%q is missing in:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "OK:") {
		t.Errorf("claims success:\n%s", out.String())
	}

	out.Reset()
	p.err = nil
	s.step(start.Add(time.Hour))
	s.step(start.Add(time.Hour + 5*time.Minute))
	if n := strings.Count(out.String(), "\n"); n != 1 || !strings.Contains(out.String(), "OK: port 1000") {
		t.Errorf("want one line once it works again, got:\n%s", out.String())
	}
}
