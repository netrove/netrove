package output

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

var knownHostsMu sync.Mutex

// trustOnFirstUse checks git remotes' SSH host keys against file, adding
// keys of hosts seen for the first time. A changed key is refused; remove
// the host's line from the file to accept a new key.
func trustOnFirstUse(file string) ssh.HostKeyCallback {
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		knownHostsMu.Lock()
		defer knownHostsMu.Unlock()
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			return err
		}
		f, err := os.OpenFile(file, os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // path is inside the data directory
		if err != nil {
			return err
		}
		_ = f.Close()
		check, err := knownhosts.New(file)
		if err != nil {
			return fmt.Errorf("read %s: %w", file, err)
		}
		err = check(hostname, remote, key)
		var ke *knownhosts.KeyError
		if errors.As(err, &ke) && len(ke.Want) == 0 {
			line := knownhosts.Line([]string{knownhosts.Normalize(hostname)}, key)
			f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec // path is inside the data directory
			if err != nil {
				return err
			}
			if _, err := f.WriteString(line + "\n"); err != nil {
				_ = f.Close()
				return err
			}
			return f.Close()
		}
		if errors.As(err, &ke) {
			return fmt.Errorf("the SSH host key of git remote %s changed; if that is expected, remove its line from %s", hostname, file)
		}
		return err
	}
}
