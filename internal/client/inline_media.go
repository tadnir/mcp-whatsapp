package client

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/sealjay/mcp-whatsapp/internal/security"
)

// MaxInlineMediaBytes caps a file sent as base64 in a tool call. It matches
// WhatsApp's 16 MB limit for images and videos.
const MaxInlineMediaBytes = 16 << 20

// inlineExtByType names a file whose caller gave no usable extension, from
// its sniffed content type, so mediaTypeFromExt sends it as the right kind.
var inlineExtByType = map[string]string{
	"image/jpeg":      ".jpg",
	"image/png":       ".png",
	"image/gif":       ".gif",
	"image/webp":      ".webp",
	"video/mp4":       ".mp4",
	"application/pdf": ".pdf",
	"application/ogg": ".ogg",
}

// StageInlineMedia decodes base64 file bytes (plain, or a `data:` URL) into a
// fresh directory under the media root, so a caller with no access to the
// server's disk can still send a file. It returns the file's path and a
// cleanup that removes the directory; call it once the send is done.
func (c *Client) StageInlineMedia(filename, data string) (string, func(), error) {
	if c.allowedMediaRoot == "" {
		return "", nil, errors.New("no media root configured")
	}
	data = strings.TrimSpace(data)
	if strings.HasPrefix(data, "data:") {
		comma := strings.IndexByte(data, ',')
		if comma < 0 || !strings.HasSuffix(data[:comma], ";base64") {
			return "", nil, errors.New("media_base64: data URL must be base64-encoded")
		}
		data = data[comma+1:]
	}
	if base64.StdEncoding.DecodedLen(len(data)) > MaxInlineMediaBytes+3 {
		return "", nil, fmt.Errorf("media_base64: file is over %d MB", MaxInlineMediaBytes>>20)
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		if raw, err = base64.RawStdEncoding.DecodeString(data); err != nil {
			return "", nil, fmt.Errorf("media_base64: not valid base64: %w", err)
		}
	}
	if len(raw) == 0 {
		return "", nil, errors.New("media_base64: file is empty")
	}
	if len(raw) > MaxInlineMediaBytes {
		return "", nil, fmt.Errorf("media_base64: file is over %d MB", MaxInlineMediaBytes>>20)
	}

	name := ""
	if filename != "" {
		name = security.SafeFilename(filename)
	}
	if filepath.Ext(name) == "" {
		sniffed := strings.SplitN(http.DetectContentType(raw), ";", 2)[0]
		ext, ok := inlineExtByType[sniffed]
		if !ok {
			ext = ".bin"
		}
		if name == "" {
			name = "file"
		}
		name += ext
	}

	if err := os.MkdirAll(c.allowedMediaRoot, 0o700); err != nil {
		return "", nil, fmt.Errorf("create media root: %w", err)
	}
	dir, err := os.MkdirTemp(c.allowedMediaRoot, "inline-")
	if err != nil {
		return "", nil, fmt.Errorf("stage media: %w", err)
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("stage media: %w", err)
	}
	return path, cleanup, nil
}
