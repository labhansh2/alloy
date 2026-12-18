package localstate

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"alloy/internal/credentialstore"

	"github.com/gofrs/flock"
)

const storageLockTimeout = time.Second

// BindStorage fixes the owner of a managed namespace across restarts. Keep
// this beside user config, since changing ALLOY_HOME must not bypass the check.
// This short metadata lock is independent of the live publication reservation.
func BindStorage(ctx context.Context, alias, namespace string) (string, error) {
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
	if err := claimStorage(ctx, dir, owner); err != nil {
		return "", err
	}

	return dir, nil
}

func claimStorage(ctx context.Context, dir, owner string) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}

	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return errors.New("server storage directory must be private")
	}

	lockPath := filepath.Join(dir, "owner.lock")
	if info, err := os.Lstat(lockPath); err == nil {
		if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
			return errors.New("server storage lock must be a private regular file")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}

	lock := flock.New(lockPath, flock.SetFlag(os.O_CREATE|os.O_RDWR|safeOpen), flock.SetPermissions(0600))
	defer lock.Close()

	// Registration may be holding the server mutex. Bound the wait even
	// when the caller has no deadline, while allowing brief contention.
	lockCtx, cancel := context.WithTimeout(ctx, storageLockTimeout)
	defer cancel()

	if _, err := lock.TryLockContext(lockCtx, 10*time.Millisecond); err != nil {
		return fmt.Errorf("acquire server storage lock: %w", err)
	}

	if err := ctx.Err(); err != nil {
		return err
	}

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
