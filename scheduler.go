package main

import (
	"errors"
	"log"
	"strconv"
	"time"

	"windscribe-ephemeral-port-torrent/config"
	"windscribe-ephemeral-port-torrent/portforward"
	"windscribe-ephemeral-port-torrent/windscribe"
)

// logTime is used for times in log messages.
const logTime = "Mon 2 Jan 15:04 MST"

// scheduler decides when to talk to the port provider and when to only verify
// that the torrent clients still use the forwarded port. The two are separate
// so that frequent checks never cause requests to the provider.
type scheduler struct {
	cfg      *config.Config
	provider portforward.PortProvider
	clients  []portforward.TorrentClient

	port *portforward.Port
	// nextUpdate is when the provider has to be contacted again.
	nextUpdate time.Time
	// renew makes the next provider update replace a port that is still valid.
	renew bool
}

func newScheduler(cfg *config.Config, provider portforward.PortProvider, clients []portforward.TorrentClient) *scheduler {
	return &scheduler{cfg: cfg, provider: provider, clients: clients}
}

// step does the work that is due at now and returns when to run again.
func (s *scheduler) step(now time.Time) time.Time {
	updated := false
	if !now.Before(s.nextUpdate) {
		updated = s.updateProvider(now)
	}

	ok := s.syncClients()

	next := s.nextUpdate
	if s.cfg.CheckInterval > 0 {
		next = earliest(next, now.Add(s.cfg.CheckInterval))
	}
	if !ok {
		next = earliest(next, now.Add(s.cfg.TorrentRetryDelay))
	}
	if !ok {
		log.Printf("Trying again at %s", next.Format(logTime))
	} else if updated {
		log.Printf("OK: port %d is set everywhere, next renewal %s", s.port.Port, s.nextUpdate.Format(logTime))
	}
	return next
}

// updateProvider reports whether the provider confirmed a port.
func (s *scheduler) updateProvider(now time.Time) bool {
	update := s.provider.UpdatePort
	if s.renew {
		log.Printf("Renewing the Windscribe port")
		update = s.provider.RenewPort
	}

	port, err := update()
	if err == nil && !s.renew && !port.Expires.After(now) {
		log.Printf("The Windscribe port has expired, replacing it")
		port, err = s.provider.RenewPort()
	}
	if err != nil {
		// renew stays set so that the retry finishes the renewal.
		s.nextUpdate = now.Add(s.cfg.WindscribeRetryDelay)
		s.port, _ = s.provider.GetPort()
		s.logProviderError(now, err)
		return false
	}

	s.port = &port
	s.nextUpdate, s.renew = nextRenewal(now, port.Expires, s.cfg.RenewAt, s.cfg.WindscribeExtraDelay)
	if !s.nextUpdate.After(now) {
		// The reported expiry has passed although the port still exists.
		s.nextUpdate = now.Add(s.cfg.WindscribeRetryDelay)
	}
	return true
}

// logProviderError says what is wrong, what to do and how urgent it is.
func (s *scheduler) logProviderError(now time.Time, err error) {
	if errors.Is(err, windscribe.ErrInvalidToken) {
		log.Print("ERROR: Windscribe rejected the token. Sign in to the Windscribe desktop app, put its new authHash in WINDSCRIBE_AUTH_HASH and restart this container")
	} else {
		log.Printf("ERROR: could not update the Windscribe port: %v", err)
	}

	state := "no port is known to work until then"
	if s.port != nil && s.port.Expires.After(now) {
		state = "port " + strconv.Itoa(s.port.Port) + " works until " + s.port.Expires.In(now.Location()).Format(logTime)
	}
	log.Printf("Trying Windscribe again at %s, %s", s.nextUpdate.Format(logTime), state)
}

// syncClients makes every client use the current port and reports whether all
// of them do. Nothing is logged for clients that already do.
func (s *scheduler) syncClients() bool {
	if s.port == nil {
		return true
	}

	ok := true
	for _, client := range s.clients {
		if !syncClient(client, s.port.Port) {
			ok = false
		}
	}
	return ok
}

func syncClient(client portforward.TorrentClient, port int) bool {
	name := client.Name()

	current, err := client.GetPort()
	if err != nil {
		log.Printf("ERROR: could not read the port from %s: %v", name, err)
		return false
	}
	if current == port {
		return true
	}

	was := strconv.Itoa(current)
	if current == 0 {
		was = "not set"
	}
	if err := client.SetPort(port); err != nil {
		log.Printf("ERROR: could not set port %d in %s: %v", port, name, err)
		return false
	}
	if current, err = client.GetPort(); err != nil || current != port {
		log.Printf("ERROR: %s did not accept port %d, it reports %d (%v)", name, port, current, err)
		return false
	}
	log.Printf("Set port %d in %s (was %s)", port, name, was)
	return true
}

// nextRenewal returns when the port has to be renewed and whether it will
// still be valid by then. With a renewal time of day it picks the last such
// moment before the port expires, otherwise it waits for the port to expire.
func nextRenewal(now, expires time.Time, at *config.TimeOfDay, extraDelay time.Duration) (time.Time, bool) {
	if at != nil {
		local := expires.In(now.Location())
		y, m, d := local.Date()
		candidate := time.Date(y, m, d, at.Hour, at.Minute, 0, 0, now.Location())
		if !candidate.Before(expires) {
			candidate = time.Date(y, m, d-1, at.Hour, at.Minute, 0, 0, now.Location())
		}
		if candidate.After(now) {
			return candidate, true
		}
	}
	return expires.Add(extraDelay), false
}

func earliest(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}
