package localstate

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

var (
	secretPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{32,128}$`)
	errUnsafe     = errors.New("cannot establish private local state (requires owner-only permissions on Linux or macOS with ACL support)")
	errInvalid    = errors.New("invalid or inactive local binding")
)

// Binding is a snapshot for one run. Never retry a request with a new binding.
type Binding struct {
	Version    int    `json:"version"`
	URL        string `json:"url"`
	Token      string `json:"token"`
	Generation string `json:"generation"`
}

func (b Binding) String() string   { return "localstate.Binding{credentials:redacted}" }
func (b Binding) GoString() string { return b.String() }

func (b Binding) valid() bool {
	addr, err := netip.ParseAddrPort(strings.TrimPrefix(b.URL, "http://"))

	return err == nil && addr.Addr().IsLoopback() && addr.Addr().Zone() == "" && addr.Port() != 0 &&
		b.URL == "http://"+addr.String() && b.Version == 1 && len(b.Generation) >= 26 &&
		secretPattern.MatchString(b.Token) && validName.MatchString(b.Generation)
}

// CheckDirectory verifies a private directory without following its final component.
// The embedding application supplies a trusted, stable parent of the Alloy root.
func CheckDirectory(path string) error {
	f, err := os.OpenFile(path, os.O_RDONLY|safeOpen, 0)
	if err != nil {
		return err
	}
	defer f.Close()

	if !private(f, true) {
		return errUnsafe
	}

	return nil
}

func openPrivate(path string, flags int) (*os.File, error) {
	f, err := os.OpenFile(path, flags|safeOpen, 0600)
	if err != nil {
		return nil, err
	}

	if !private(f, false) {
		f.Close()
		return nil, errUnsafe
	}

	return f, nil
}

func prefix(root, name string, create bool) (string, error) {
	if err := ValidateName(name); err != nil {
		return "", err
	}

	if !filepath.IsAbs(root) {
		return "", errUnsafe
	}

	dir := filepath.Join(root, ".discovery")
	for _, path := range []string{root, dir} {
		if create {
			if err := os.MkdirAll(path, 0700); err != nil {
				return "", err
			}
		}

		if err := CheckDirectory(path); err != nil {
			return "", err
		}
	}
	// Hex preserves case on case-insensitive volumes and avoids device names.
	return filepath.Join(dir, hex.EncodeToString([]byte(name))), nil
}

// Reservation owns a persistent name lock and, after Publish, an exclusive
// lock on the exact inode containing this generation. Never unlink the name
// lock: concurrent contenders must all synchronize on the same inode.
type Reservation struct {
	mu           sync.Mutex
	path         string
	lock, record *os.File
	generation   string
	withdrawn    bool
}

func Reserve(root, name string) (*Reservation, error) {
	base, err := prefix(root, name, true)
	if err != nil {
		return nil, err
	}

	lock, err := openPrivate(base+".lock", os.O_CREATE|os.O_RDWR)
	if err != nil {
		return nil, err
	}

	if ok, err := tryLock(lock, true); err != nil || !ok {
		lock.Close()

		if err != nil {
			return nil, err
		}

		return nil, errors.New("local server name already reserved")
	}

	r := &Reservation{path: base + ".json", lock: lock, generation: rand.Text()}
	if err := r.removeStale(); err != nil {
		lock.Close()
		return nil, err
	}

	return r, nil
}

func (r *Reservation) removeStale() error {
	f, err := openPrivate(r.path, os.O_RDONLY)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	if err != nil {
		return err
	}

	defer f.Close()

	if ok, err := tryLock(f, false); err != nil || !ok {
		return errInvalid
	}

	return os.Remove(r.path)
}

func (r *Reservation) Generation() string { return r.generation }

// Publish makes a listening endpoint visible in one rename. The name lock
// stores only a checksum, binding all fields to this owner. Acquire the
// record lock before rename so no observer can see a partially ready file.
func (r *Reservation) Publish(url, token string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	binding := Binding{Version: 1, URL: url, Token: token, Generation: r.generation}
	if r.lock == nil || r.withdrawn || r.record != nil || !binding.valid() {
		return errInvalid
	}

	data, err := json.MarshalIndent(binding, "", "  ")
	if err != nil {
		return errInvalid
	}

	data = append(data, '\n')

	if !sameFile(r.lock, r.lock.Name()) || !private(r.lock, false) {
		return errUnsafe
	}

	if err := CheckDirectory(filepath.Dir(r.path)); err != nil {
		return err
	}

	f, err := os.CreateTemp(filepath.Dir(r.path), ".publish-*")
	if err != nil {
		return err
	}

	defer func() {
		if r.record != f {
			f.Close()
			os.Remove(f.Name())
		}
	}()

	if !private(f, false) {
		return errUnsafe
	}

	if ok, err := tryLock(f, true); err != nil || !ok {
		return errUnsafe
	}

	if _, err := f.Write(data); err != nil {
		return errors.New("cannot write local binding")
	}

	sum := sha256.Sum256(data)

	if err := r.lock.Truncate(0); err != nil {
		return err
	}

	if _, err := r.lock.WriteAt(sum[:], 0); err != nil {
		return err
	}

	if err := os.Rename(f.Name(), r.path); err != nil {
		return err
	}

	r.record = f

	return nil
}

func sameFile(f *os.File, path string) bool {
	held, err := f.Stat()
	if err != nil {
		return false
	}

	current, err := os.Lstat(path)

	return err == nil && os.SameFile(held, current)
}

// Withdraw permanently ends discovery while retaining the name during shutdown.
func (r *Reservation) Withdraw() error {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.withdraw()
}

func (r *Reservation) withdraw() error {
	r.withdrawn = true
	if r.record == nil {
		return nil
	}

	// A moved or recreated root can have an unrelated owner at the same path.
	var err error
	if sameFile(r.record, r.path) {
		err = os.Remove(r.path)
	} else {
		err = errInvalid
	}

	err = errors.Join(err, r.record.Close())
	r.record = nil

	return err
}

// Close withdraws the publication before releasing the name. Repeated or
// concurrent cleanup cannot remove the next owner's publication.
func (r *Reservation) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.lock == nil {
		return nil
	}

	err := errors.Join(r.withdraw(), r.lock.Close())
	r.lock = nil

	return err
}

// Read never dials the published address. A new owner's name lock alone
// cannot revive a stale record: test the opened inode last, after reading
// and validating it. Shared probes cannot make other probes see a publisher.
func Read(root, name string) (Binding, error) {
	base, err := prefix(root, name, false)
	if err != nil {
		return Binding{}, err
	}

	f, err := openPrivate(base+".json", os.O_RDONLY)
	if err != nil {
		return Binding{}, err
	}
	defer f.Close()

	lock, err := openPrivate(base+".lock", os.O_RDONLY)
	if err != nil {
		return Binding{}, err
	}
	defer lock.Close()
	// Do not probe the name lock for an abandoned record: even a brief
	// shared lock could needlessly block crash recovery.
	if acquired, err := tryLock(f, false); err != nil || acquired {
		return Binding{}, errInvalid
	}

	b, data, err := decodeBinding(f)
	if err != nil {
		return Binding{}, err
	}

	sum := sha256.Sum256(data)

	stored, err := io.ReadAll(io.LimitReader(lock, sha256.Size+1))
	if err != nil || !bytes.Equal(stored, sum[:]) {
		return Binding{}, errInvalid
	}

	for _, file := range []*os.File{lock, f} {
		if acquired, err := tryLock(file, false); err != nil || acquired {
			return Binding{}, errInvalid
		}
	}

	return b, nil
}

// ReadPrivateBinding checks the file only. CLI management must also match
// its generation to a live resource publication before sending credentials.
func ReadPrivateBinding(path string) (Binding, error) {
	if err := CheckDirectory(filepath.Dir(path)); err != nil {
		return Binding{}, err
	}

	f, err := openPrivate(path, os.O_RDONLY)
	if err != nil {
		return Binding{}, err
	}
	defer f.Close()

	b, _, err := decodeBinding(f)

	return b, err
}

func decodeBinding(f *os.File) (Binding, []byte, error) {
	data, err := io.ReadAll(io.LimitReader(f, 1025))

	var b Binding
	if err != nil || len(data) > 1024 || json.Unmarshal(data, &b) != nil || !b.valid() {
		return Binding{}, nil, errInvalid
	}

	canonical, err := json.MarshalIndent(b, "", "  ")
	if err != nil || !bytes.Equal(data, append(canonical, '\n')) {
		return Binding{}, nil, errInvalid
	}

	return b, data, nil
}
