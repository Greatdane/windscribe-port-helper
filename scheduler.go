package main

import (
	"log"
	"time"

	"windscribe-ephemeral-port-torrent/config"
	"windscribe-ephemeral-port-torrent/portforward"
)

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
		s.updateProvider(now)
		updated = true
	}

	ok := s.syncClients(updated)

	next := s.nextUpdate
	if s.cfg.CheckInterval > 0 {
		next = earliest(next, now.Add(s.cfg.CheckInterval))
	}
	if !ok {
		next = earliest(next, now.Add(s.cfg.TorrentRetryDelay))
	}
	if updated || !ok {
		log.Printf("Next check at %s, next windscribe update at %s",
			next.Format(time.RFC3339), s.nextUpdate.Format(time.RFC3339))
	}
	return next
}

func (s *scheduler) updateProvider(now time.Time) {
	update := s.provider.UpdatePort
	if s.renew {
		log.Printf("Renewing windscribe port before it expires")
		update = s.provider.RenewPort
	}

	port, err := update()
	if err == nil && !s.renew && !port.Expires.After(now) {
		log.Printf("Windscribe still lists an expired port, replacing it")
		port, err = s.provider.RenewPort()
	}
	if err != nil {
		// renew stays set so that the retry finishes the renewal.
		log.Printf("Windscribe update failed: %v", err)
		s.nextUpdate = now.Add(s.cfg.WindscribeRetryDelay)
		s.port, _ = s.provider.GetPort()
		return
	}

	s.port = &port
	s.nextUpdate, s.renew = nextRenewal(now, port.Expires, s.cfg.RenewAt, s.cfg.WindscribeExtraDelay)
	if !s.nextUpdate.After(now) {
		// The reported expiry has passed although the port still exists.
		s.nextUpdate = now.Add(s.cfg.WindscribeRetryDelay)
	}
}

// syncClients makes every client use the current port and reports whether all
// of them do. Matching ports are only logged when verbose is set.
func (s *scheduler) syncClients(verbose bool) bool {
	if s.port == nil {
		if verbose {
			log.Printf("Windscribe port is unknown, leaving the clients unchanged")
		}
		return true
	}

	ok := true
	for _, client := range s.clients {
		if !syncClient(client, s.port.Port, verbose) {
			ok = false
		}
	}
	return ok
}

func syncClient(client portforward.TorrentClient, port int, verbose bool) bool {
	name := client.Name()

	current, err := client.GetPort()
	if err != nil {
		log.Printf("%s update failed: %v", name, err)
		return false
	}
	if current == port {
		if verbose {
			log.Printf("%s port (%d) already matches windscribe port", name, current)
		}
		return true
	}

	log.Printf("%s port (%d) does not match windscribe port (%d)", name, current, port)
	if err := client.SetPort(port); err != nil {
		log.Printf("%s update failed: %v", name, err)
		return false
	}
	if current, err = client.GetPort(); err != nil || current != port {
		log.Printf("Unable to set %s port! Current %s port: %d", name, name, current)
		return false
	}
	log.Printf("%s port updated", name)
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
