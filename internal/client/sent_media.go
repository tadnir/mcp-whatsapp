package client

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// DeleteSentMediaFromEnv reads WHATSAPP_MCP_DELETE_SENT_MEDIA, a boolean.
// Unset means false: files in the media root are the operator's.
func DeleteSentMediaFromEnv() (bool, error) {
	raw := strings.TrimSpace(os.Getenv("WHATSAPP_MCP_DELETE_SENT_MEDIA"))
	if raw == "" {
		return false, nil
	}
	on, err := strconv.ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("WHATSAPP_MCP_DELETE_SENT_MEDIA: %q is not true or false", raw)
	}
	return on, nil
}

// RemoveSentMedia deletes the file at path, as returned by ValidateMediaPath,
// once r says it was sent, if the client is configured to. A failed send
// keeps the file, so it can be tried again. A file that can't be deleted is
// only logged: the message is already out.
func (c *Client) RemoveSentMedia(path string, r SendResult) {
	if !c.deleteSentMedia || !r.Success {
		return
	}
	if err := os.Remove(path); err != nil {
		c.log.Warnf("Failed to delete a sent file: %v", pathless(err))
	}
}
