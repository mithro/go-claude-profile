package launcher

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// SingletonAsk hands a command line to the running Chrome on dest over its
// own socket, as a second `google-chrome` would. Unlike the google-chrome
// launcher, this neither kills a hung Chrome nor starts a second one. False
// if it does not answer within timeout.
func SingletonAsk(home string) func(dest string, timeout time.Duration, args ...string) bool {
	return func(dest string, timeout time.Duration, args ...string) bool {
		target, err := os.Readlink(filepath.Join(dest, "SingletonSocket"))
		if err != nil {
			return false
		}
		c, err := net.DialTimeout("unix", target, timeout)
		if err != nil {
			return false
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(timeout))
		msg := strings.Join(append([]string{"START", home, "google-chrome"}, args...), "\x00")
		if _, err := c.Write([]byte(msg)); err != nil {
			return false
		}
		c.(*net.UnixConn).CloseWrite()
		buf := make([]byte, 64)
		n, _ := c.Read(buf)
		return strings.HasPrefix(string(buf[:n]), "ACK")
	}
}

// parseAuthStatus is the email in `claude auth status` JSON output.
func parseAuthStatus(out string) string {
	var v struct {
		Email string `json:"email"`
	}
	if json.Unmarshal([]byte(out), &v) != nil {
		return ""
	}
	return strings.TrimSpace(v.Email)
}
