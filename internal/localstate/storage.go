package localstate

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"alloy/internal/credentialstore"

	"github.com/gofrs/flock"
)

// BindStorage fixes the owner of a managed namespace across restarts. Keep
// this beside user config, since changing ALLOY_HOME must not bypass the check.
// This short metadata lock is independent of the live publication reservation.
func BindStorage(alias, namespace string) (string, error) {
	if err := credentialstore.ValidateLabel(alias); err != nil {
		return "", fmt.Errorf("invalid server name: %w", err)
	}

	if err := credentialstore.ValidateLabel(namespace); err != nil {
		return "", err
	}

	root, err := Root()
	if err != nil {
		return "", err
	}

	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}

	dir := filepath.Join(base, "alloy", "servers", fmt.Sprintf("%x", sha256.Sum256([]byte(namespace))))

	// Labels exclude NUL. Keep account names and home paths out of metadata.
	owner := fmt.Sprintf("v1:%x\n", sha256.Sum256([]byte(alias+"\x00"+root)))
	if err := claimStorage(dir, owner); err != nil {
		return "", err
	}

	return dir, nil
}

func claimStorage(dir, owner string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}

	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return errors.New("server storage directory must be private")
	}

	lock := flock.New(filepath.Join(dir, "owner.lock"), flock.SetPermissions(0600))
	if err := lock.Lock(); err != nil {
		return err
	}
	defer lock.Close()

	path := filepath.Join(dir, "owner")

	data, err := credentialstore.ReadPrivateFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if _, err := os.Lstat(filepath.Join(dir, "events.sqlite")); !errors.Is(err, os.ErrNotExist) {
			return errors.New("cannot establish ownership of existing named event store")
		}

		return credentialstore.WritePrivateFile(path, []byte(owner))
	}

	if err != nil {
		return err
	}

	if string(data) != owner {
		return errors.New("storage namespace belongs to another alias or Alloy home; restore the original configuration or choose a different WithStorageNamespace")
	}

	return nil
}
