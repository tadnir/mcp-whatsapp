package client

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.mau.fi/whatsmeow"

	"github.com/sealjay/mcp-whatsapp/internal/store"
)

const cleanupJID = "447700000099@s.whatsapp.net"

func age(t *testing.T, path string, by time.Duration) {
	t.Helper()
	at := time.Now().Add(-by)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func writeFile(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return !errors.Is(err, os.ErrNotExist)
}

func TestCleanMediaCache(t *testing.T) {
	old, mediaRoot, c := seedCacheHit(t, cleanupJID, "M-OLD", "old.jpg")
	storeDir := filepath.Dir(mediaRoot)
	in := func(parts ...string) string { return filepath.Join(append([]string{storeDir}, parts...)...) }
	hexID := hex.EncodeToString([]byte("M-NEW"))

	leftover := writeFile(t, in("123@g.us", hexID, ".download-1"))
	recent := writeFile(t, in(cleanupJID, hexID, "new.jpg"))
	outside := writeFile(t, in("elsewhere.txt"))
	keep := []string{
		recent, outside,
		writeFile(t, filepath.Join(mediaRoot, "saved.jpg")),
		writeFile(t, in(cleanupJID, "not-hex", "a.jpg")),
		writeFile(t, in("notachat", hexID, "a.jpg")),
		in("messages.db"),
	}
	link := in(cleanupJID, hexID, "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range append(keep[1:], old, leftover) {
		age(t, path, 48*time.Hour)
	}

	c.cleanMediaCache(time.Now().Add(-24 * time.Hour))

	for _, path := range []string{old, filepath.Dir(old), leftover, in("123@g.us")} {
		if exists(path) {
			t.Errorf("%s was kept", path)
		}
	}
	for _, path := range append(keep, link) {
		if !exists(path) {
			t.Errorf("%s was deleted", path)
		}
	}
}

func TestCleanMediaCache_LeavesMediaRootInsideAChatDir(t *testing.T) {
	old, _, c := seedCacheHit(t, cleanupJID, "M-ROOT", "a.jpg")
	c.allowedMediaRoot = filepath.Dir(old)
	age(t, old, 48*time.Hour)
	c.cleanMediaCache(time.Now().Add(-24 * time.Hour))
	if !exists(old) {
		t.Fatal("a file under the media root was deleted")
	}
}

func TestDownload_CacheHitKeepsFileFromCleanup(t *testing.T) {
	path, _, c := seedCacheHit(t, cleanupJID, "M-HIT", "a.jpg")
	age(t, path, 48*time.Hour)
	if got := c.Download(context.Background(), "M-HIT", cleanupJID, ""); !got.Success {
		t.Fatal(got.Message)
	}
	c.cleanMediaCache(time.Now().Add(-24 * time.Hour))
	if !exists(path) {
		t.Fatal("a file that was just used was deleted")
	}
}

// The cleanup removes a message's empty directory while its file is still
// downloading, and a cleaned file downloads again.
func TestDownload_SurvivesCleanup(t *testing.T) {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	data := []byte("file bytes")
	sum := sha256.Sum256(data)
	if err := s.StoreChat(cleanupJID, "test", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.StoreMessage(context.Background(), store.Message{
		ID: "M1", ChatJID: cleanupJID, Sender: cleanupJID, Timestamp: time.Now(),
		MediaType: "document", Filename: "a.bin", URL: "https://example.com/a", DirectPath: "/a",
	}, []byte("key"), sum[:], sum[:], uint64(len(data))); err != nil {
		t.Fatal(err)
	}
	c := newClientWithStore(t, s)
	downloads := 0
	c.downloadMedia = func(context.Context, whatsmeow.DownloadableMessage) ([]byte, error) {
		downloads++
		c.cleanMediaCache(time.Now().Add(-24 * time.Hour))
		return data, nil
	}

	for want := 1; want <= 2; want++ {
		got := c.Download(context.Background(), "M1", cleanupJID, "")
		if !got.Success || !exists(got.Path) {
			t.Fatalf("download %d: %+v", want, got)
		}
		if downloads != want {
			t.Fatalf("downloads = %d, want %d", downloads, want)
		}
		age(t, got.Path, 48*time.Hour)
		c.cleanMediaCache(time.Now().Add(-24 * time.Hour))
		if exists(got.Path) {
			t.Fatal("the expired file was kept")
		}
	}
}

func TestStartMediaCleanup(t *testing.T) {
	path, _, c := seedCacheHit(t, cleanupJID, "M-START", "a.jpg")
	age(t, path, 48*time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	c.StartMediaCleanup(ctx, 0)
	time.Sleep(50 * time.Millisecond)
	if !exists(path) {
		t.Fatal("a ttl of 0 deleted a file")
	}

	c.StartMediaCleanup(ctx, 24*time.Hour)
	for deadline := time.Now().Add(5 * time.Second); exists(path); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the expired file was not deleted at startup")
		}
	}
}

func TestMediaTTLFromEnv(t *testing.T) {
	for _, tc := range []struct {
		env  string
		want time.Duration
		bad  bool
	}{
		{"", DefaultMediaTTL, false},
		{"0", 0, false},
		{" 168h ", 168 * time.Hour, false},
		{"7", 0, true},
		{"-1h", 0, true},
	} {
		t.Setenv("WHATSAPP_MCP_MEDIA_TTL", tc.env)
		got, err := MediaTTLFromEnv()
		if got != tc.want || (err != nil) != tc.bad {
			t.Errorf("%q: got %v, %v", tc.env, got, err)
		}
	}
}
