package client

import (
	"context"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// DefaultMediaTTL is how long a downloaded file stays in the cache after it
// was last used. It only has to outlive a follow-up resources/read and its
// retries: a file that is gone is fetched from WhatsApp again.
const DefaultMediaTTL = 24 * time.Hour

// mediaCleanupInterval is how often the cache is checked for expired files.
const mediaCleanupInterval = 24 * time.Hour

// MediaTTLFromEnv reads WHATSAPP_MCP_MEDIA_TTL, a Go duration such as "24h".
// Unset means DefaultMediaTTL; "0" keeps downloaded files forever.
func MediaTTLFromEnv() (time.Duration, error) {
	raw := strings.TrimSpace(os.Getenv("WHATSAPP_MCP_MEDIA_TTL"))
	if raw == "" {
		return DefaultMediaTTL, nil
	}
	ttl, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("WHATSAPP_MCP_MEDIA_TTL: %w", err)
	}
	if ttl < 0 {
		return 0, fmt.Errorf("WHATSAPP_MCP_MEDIA_TTL: %q is negative", raw)
	}
	return ttl, nil
}

// StartMediaCleanup deletes cached media unused for ttl, now and then once
// a day until ctx is done. A ttl of 0 turns it off.
func (c *Client) StartMediaCleanup(ctx context.Context, ttl time.Duration) {
	if ttl <= 0 {
		return
	}
	go func() {
		// A shorter ttl is checked more often, but never in a tight loop.
		ticker := time.NewTicker(max(min(mediaCleanupInterval, ttl), time.Minute))
		defer ticker.Stop()
		for {
			c.cleanMediaCache(time.Now().Add(-ttl))
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}

// cleanMediaCache deletes the cached media last used before cutoff, and the
// directories that leaves empty. It looks only where Download writes,
// <store>/<chat_jid>/<hex(message_id)>/, so the databases and the media root
// are never touched. Symlinks are not followed.
func (c *Client) cleanMediaCache(cutoff time.Time) {
	storeDir, err := filepath.Abs(c.store.Dir())
	if err != nil {
		c.log.Warnf("Media cleanup: resolve store dir: %v", err)
		return
	}
	chats, err := os.ReadDir(storeDir)
	if err != nil {
		c.log.Warnf("Media cleanup: %v", err)
		return
	}

	var files int
	var size int64
	for _, chat := range chats {
		chatDir := filepath.Join(storeDir, chat.Name())
		if !chat.IsDir() || !strings.Contains(chat.Name(), "@") || c.holdsMediaRoot(chatDir) {
			continue
		}
		messages, err := os.ReadDir(chatDir)
		if err != nil {
			c.log.Warnf("Media cleanup: read a chat's cache: %v", pathless(err))
			continue
		}
		for _, message := range messages {
			if _, err := hex.DecodeString(message.Name()); err != nil || !message.IsDir() {
				continue
			}
			n, freed, err := c.cleanMessageDir(filepath.Join(chatDir, message.Name()), cutoff)
			if err != nil {
				c.log.Warnf("Media cleanup: %v", pathless(err))
			}
			files += n
			size += freed
		}
		c.mediaMu.Lock()
		_ = os.Remove(chatDir) // only succeeds when empty
		c.mediaMu.Unlock()
	}
	if files > 0 {
		c.log.Infof("Media cleanup: deleted %d unused file(s), %d bytes", files, size)
	}
}

// cleanMessageDir deletes the files in one message's cache directory last
// used before cutoff, then the directory if it is empty. It holds mediaMu, so
// a file Download is about to return can't be deleted under it.
func (c *Client) cleanMessageDir(dir string, cutoff time.Time) (files int, size int64, err error) {
	c.mediaMu.Lock()
	defer c.mediaMu.Unlock()

	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, 0, err
	}
	for _, entry := range entries {
		info, infoErr := entry.Info()
		if infoErr != nil {
			err = infoErr
			continue
		}
		if !info.Mode().IsRegular() || !info.ModTime().Before(cutoff) {
			continue
		}
		if rmErr := os.Remove(filepath.Join(dir, entry.Name())); rmErr != nil {
			err = rmErr
			continue
		}
		files++
		size += info.Size()
	}
	_ = os.Remove(dir) // only succeeds when empty
	return files, size, err
}

// touchCachedMedia marks a cached file as used now, so the cleanup keeps it
// for another ttl. The modification time is used because access times are
// often off.
func (c *Client) touchCachedMedia(path string) error {
	c.mediaMu.Lock()
	defer c.mediaMu.Unlock()
	now := time.Now()
	return os.Chtimes(path, now, now)
}

// holdsMediaRoot reports whether the media root is dir or inside it: files
// there belong to the operator.
func (c *Client) holdsMediaRoot(dir string) bool {
	if c.allowedMediaRoot == "" {
		return false
	}
	root, err := filepath.Abs(c.allowedMediaRoot)
	if err != nil {
		return true
	}
	return root == dir || strings.HasPrefix(root, dir+string(filepath.Separator))
}

// pathless drops the path from a file error: it holds a chat's JID.
func pathless(err error) error {
	if pe, ok := err.(*fs.PathError); ok {
		return fmt.Errorf("%s: %w", pe.Op, pe.Err)
	}
	return err
}
