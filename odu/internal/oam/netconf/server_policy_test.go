// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package netconf

import (
	"strings"
	"testing"
	"time"
)

func validServerPolicy() Config {
	return Config{
		Enable:                          true,
		BindAddr:                        "127.0.0.1:830",
		HostKey:                         "host-key",
		UsersFile:                       "users",
		AcceptRetryDelay:                time.Millisecond,
		SSHHandshakeTimeout:             time.Second,
		MaxFrameBytes:                   1 << 20,
		SessionNotificationQueueEntries: 64,
	}
}

func TestConfigValidateRequiresLocalResourcePolicy(t *testing.T) {
	tests := []struct {
		name string
		edit func(*Config)
		want string
	}{
		{
			name: "frame_limit",
			edit: func(c *Config) { c.MaxFrameBytes = 0 },
			want: "max_frame_bytes",
		},
		{
			name: "notification_queue",
			edit: func(c *Config) { c.SessionNotificationQueueEntries = 0 },
			want: "session_notification_queue_entries",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := validServerPolicy()
			tc.edit(&cfg)
			err := cfg.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Validate error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestSessionUsesConfiguredNotificationQueue(t *testing.T) {
	s := &Session{
		notifier:                        NewNotifier(),
		sessionNotificationQueueEntries: 7,
	}
	s.installSubscription()
	defer s.teardownSubscription()
	if got := cap(s.subInbox); got != 7 {
		t.Fatalf("subscription inbox capacity = %d, want 7", got)
	}
}
