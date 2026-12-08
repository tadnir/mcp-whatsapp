package client

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// pngHeader is enough for http.DetectContentType to say image/png.
var pngHeader = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")

func TestStageInlineMedia(t *testing.T) {
	root := t.TempDir()
	c := &Client{allowedMediaRoot: root}
	b64 := base64.StdEncoding.EncodeToString(pngHeader)

	cases := []struct {
		name, filename, data, wantBase string
	}{
		{"named", "ramen.jpg", b64, "ramen.jpg"},
		{"sniffed", "", b64, "file.png"},
		{"name without extension", "ramen", b64, "ramen.png"},
		{"data URL", "", "data:image/png;base64," + b64, "file.png"},
		{"path in name", "../../etc/x.png", b64, "x.png"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path, cleanup, err := c.StageInlineMedia(tc.filename, tc.data)
			if err != nil {
				t.Fatalf("StageInlineMedia: %v", err)
			}
			if filepath.Base(path) != tc.wantBase {
				t.Fatalf("got name %q, want %q", filepath.Base(path), tc.wantBase)
			}
			if !strings.HasPrefix(path, root+string(os.PathSeparator)) {
				t.Fatalf("staged outside the media root: %s", path)
			}
			if _, err := c.ValidateMediaPath(path); err != nil {
				t.Fatalf("staged path rejected: %v", err)
			}
			got, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(got, pngHeader) {
				t.Fatalf("staged bytes differ (err %v)", err)
			}
			cleanup()
			if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
				t.Fatalf("cleanup left %s behind", filepath.Dir(path))
			}
		})
	}
}

func TestStageInlineMedia_Rejects(t *testing.T) {
	c := &Client{allowedMediaRoot: t.TempDir()}
	for name, data := range map[string]string{
		"not base64":     "!!!",
		"empty":          "",
		"non-base64 URL": "data:image/png,abc",
		"too big":        strings.Repeat("A", (MaxInlineMediaBytes/3+2)*4),
	} {
		if _, _, err := c.StageInlineMedia("x.png", data); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	if _, _, err := (&Client{}).StageInlineMedia("x.png", base64.StdEncoding.EncodeToString(pngHeader)); err == nil {
		t.Error("expected an error without a media root")
	}
}
