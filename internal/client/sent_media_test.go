package client

import (
	"path/filepath"
	"testing"
)

func TestRemoveSentMedia(t *testing.T) {
	for _, tc := range []struct {
		name         string
		on, sent     bool
		wantLeftover bool
	}{
		{"sent", true, true, false},
		{"failed send", true, false, true},
		{"turned off", false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeFile(t, filepath.Join(t.TempDir(), "a.jpg"))
			other := writeFile(t, filepath.Join(filepath.Dir(path), "b.jpg"))
			c := newClientWithStore(t, nil)
			c.deleteSentMedia = tc.on
			c.RemoveSentMedia(path, SendResult{Success: tc.sent})
			if exists(path) != tc.wantLeftover {
				t.Errorf("file exists = %v, want %v", exists(path), tc.wantLeftover)
			}
			if !exists(other) {
				t.Error("another file was deleted")
			}
		})
	}
}

func TestDeleteSentMediaFromEnv(t *testing.T) {
	for _, tc := range []struct {
		env       string
		want, bad bool
	}{{"", false, false}, {"true", true, false}, {"0", false, false}, {"maybe", false, true}} {
		t.Setenv("WHATSAPP_MCP_DELETE_SENT_MEDIA", tc.env)
		got, err := DeleteSentMediaFromEnv()
		if got != tc.want || (err != nil) != tc.bad {
			t.Errorf("%q: got %v, %v", tc.env, got, err)
		}
	}
}
