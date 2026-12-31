// Command windscribe-ephemeral-port-torrent keeps a forwarded Windscribe port
// configured as a torrent client's listen port, renewing it on expiration.
package main

import (
	"context"
	"log"
	"time"
	_ "time/tzdata" // lets TZ work in images without a time zone database

	"windscribe-ephemeral-port-torrent/config"
	"windscribe-ephemeral-port-torrent/portforward"
	"windscribe-ephemeral-port-torrent/torrent/deluge"
	"windscribe-ephemeral-port-torrent/torrent/gluetun"
	"windscribe-ephemeral-port-torrent/torrent/qbittorrent"
	"windscribe-ephemeral-port-torrent/torrent/transmission"
	"windscribe-ephemeral-port-torrent/windscribe"
)

func main() {
	cfg, err := config.Load(".env")
	if err != nil {
		log.Fatal(err)
	}

	provider := windscribe.New(cfg.WindscribeAuthHash)

	s := newScheduler(cfg, provider, initTorrentClients(cfg))
	for {
		// Use the wall clock and sleep in short steps, because the monotonic
		// clock and timers may stand still while the host is suspended.
		next := s.step(time.Now().Round(0))
		for wait := time.Until(next); wait > 0; wait = time.Until(next) {
			time.Sleep(min(wait, time.Minute))
		}
	}
}

// initTorrentClients builds a client for every torrent application that has
// credentials configured. Gluetun comes first so that a VPN restart happens
// before the torrent clients are updated. Connections are established lazily so
// an unreachable client does not prevent the others from being updated.
func initTorrentClients(cfg *config.Config) []portforward.TorrentClient {
	var clients []portforward.TorrentClient

	if cfg.HasGluetun() {
		// Shared between reconnects to the control server, so that losing it
		// does not cause another VPN restart for the same port.
		restarter := &gluetun.Restarter{Enabled: cfg.GluetunRestart}
		clients = append(clients, newLazyTorrentClient("gluetun", func() (portforward.TorrentClient, error) {
			return gluetun.New(context.Background(), cfg.GluetunURL, cfg.GluetunAPIKey, restarter)
		}))
	}

	if cfg.HasDeluge() {
		clients = append(clients, newLazyTorrentClient("deluge", func() (portforward.TorrentClient, error) {
			return deluge.New(context.Background(), cfg.DelugeURL, cfg.DelugePassword, cfg.DelugeHostID)
		}))
	}

	if cfg.HasQBittorrent() {
		clients = append(clients, newLazyTorrentClient("qbittorrent", func() (portforward.TorrentClient, error) {
			return qbittorrent.New(context.Background(), cfg.QBittorrentURL, cfg.QBittorrentAPIKey)
		}))
	}

	if cfg.HasTransmission() {
		clients = append(clients, newLazyTorrentClient("transmission", func() (portforward.TorrentClient, error) {
			return transmission.New(context.Background(), cfg.TransmissionURL, cfg.TransmissionUsername, cfg.TransmissionPassword)
		}))
	}

	return clients
}
