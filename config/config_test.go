package config

import (
	"testing"
	"time"
)

func TestTimingSettings(t *testing.T) {
	t.Setenv("WINDSCRIBE_AUTH_HASH", "x")
	t.Setenv("GLUETUN_URL", "http://gluetun")
	t.Setenv("GLUETUN_API_KEY", "x")
	load := func(interval, renewAt string) (*Config, error) {
		t.Setenv("CHECK_INTERVAL", interval)
		t.Setenv("RENEW_AT", renewAt)
		return Load("does-not-exist")
	}
	if c, err := load("", ""); err != nil || c.CheckInterval != 5*time.Minute || c.RenewAt != nil {
		t.Fatalf("defaults: %+v, %v", c, err)
	}
	if c, err := load("0", "04:30"); err != nil || c.CheckInterval != 0 || *c.RenewAt != (TimeOfDay{4, 30}) {
		t.Fatalf("set: %+v, %v", c, err)
	}
	for _, name := range []string{"WINDSCRIBE_RETRY_DELAY", "TORRENT_RETRY_DELAY"} {
		t.Setenv(name, "0")
		if _, err := load("", ""); err == nil {
			t.Errorf("accepted %s=0", name)
		}
		t.Setenv(name, "")
	}
	for _, bad := range [][2]string{{"1s", ""}, {"-5m", ""}, {"5", ""}, {"", "25:00"}, {"", "4am"}} {
		if _, err := load(bad[0], bad[1]); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
