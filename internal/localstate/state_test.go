//go:build linux || (darwin && cgo)

package localstate

import (
	"bufio"
	"crypto/rand"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

const endpoint = "http://127.0.0.1:4321"

func must(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}

func reserve(t *testing.T, root, name string) *Reservation {
	t.Helper()

	r, err := Reserve(root, name)
	must(t, err)
	t.Cleanup(func() { must(t, r.Close()) })

	return r
}

func TestPrivateNames(t *testing.T) {
	for _, name := range []string{"../outside", "", ".", "a/b", "a b", "Shakudō", strings.Repeat("x", 64)} {
		if ValidateName(name) == nil {
			t.Errorf("accepted %q", name)
		}
	}

	root := filepath.Join(t.TempDir(), ".alloy")
	for _, name := range []string{"list", "LIST", "CON", "nodes"} {
		r := reserve(t, root, name)
		token := rand.Text() + rand.Text()
		must(t, r.Publish(endpoint, token))
		must(t, os.WriteFile(filepath.Join(root, "locations.json"), []byte("broken"), 0600))
		b, err := Read(root, name)
		must(t, err)

		if b.Token != token || b.Generation != r.Generation() || b.URL != endpoint || strings.Contains(fmt.Sprintf("%v %#v", b, b), token) {
			t.Fatal("incorrect or unredacted binding")
		}

		if _, err := Reserve(root, name); err == nil {
			t.Fatal("duplicate reservation")
		}
	}
}

func TestRejectInvalidEndpointsAndFailedPublication(t *testing.T) {
	root := filepath.Join(t.TempDir(), "root")
	r := reserve(t, root, "test")

	token := rand.Text() + rand.Text()
	for _, url := range []string{"https://127.0.0.1:12", "http://127.0.0.1:0", "http://[::1]:65536", "http://localhost:80", "http://host.docker.internal:80", "http://example.com:80", "http://172.16.0.1:80", "http://127.0.0.1:80/", "http://user@127.0.0.1:8", endpoint + "?", endpoint + "#"} {
		if err := r.Publish(url, token); err == nil || strings.Contains(err.Error(), token) {
			t.Fatal("invalid endpoint or secret disclosure")
		}
	}

	must(t, os.Mkdir(r.path, 0700))

	if err := r.Publish(endpoint, token); err == nil {
		t.Fatal("publish overwrote directory")
	}

	if _, err := Read(root, "test"); err == nil {
		t.Fatal("read failed publication")
	}

	must(t, os.Remove(r.path))
	must(t, r.Publish("http://[::1]:8080", token))
	must(t, r.Withdraw())

	if _, err := Reserve(root, "test"); err == nil {
		t.Fatal("lost reservation during shutdown")
	}

	if _, err := Read(root, "test"); err == nil {
		t.Fatal("read withdrawn record")
	}

	must(t, r.Close())
	next := reserve(t, root, "test")
	must(t, next.Publish(endpoint, token))
	must(t, r.Close())

	b, err := Read(root, "test")
	must(t, err)

	if b.Generation == r.Generation() {
		t.Fatal("stale generation")
	}
}

func TestCleanupAfterRootReplacement(t *testing.T) {
	root := filepath.Join(t.TempDir(), "root")
	old := reserve(t, root, "work")
	must(t, old.Publish(endpoint, rand.Text()+rand.Text()))
	must(t, os.Rename(root, root+".old"))
	next := reserve(t, root, "work")
	must(t, next.Publish(endpoint, rand.Text()+rand.Text()))

	if err := old.Close(); err == nil {
		t.Fatal("lost ownership without an error")
	}

	b, err := Read(root, "work")
	must(t, err)

	if b.Generation != next.Generation() {
		t.Fatal("cleanup affected another publication")
	}
}

func TestUnsafeState(t *testing.T) {
	for _, kind := range []string{"root", "dir", "lock", "file", "hardlink", "symlink", "link-lock", "link-dir", "link-root", "oversize", "malformed", "modified", "owner", "acl"} {
		t.Run(kind, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "root")
			r := reserve(t, root, "test")
			token := rand.Text() + rand.Text()
			must(t, r.Publish(endpoint, token))
			path := r.path

			switch kind {
			case "root":
				must(t, os.Chmod(root, 0755))
			case "dir":
				must(t, os.Chmod(filepath.Dir(path), 0750))
			case "lock":
				must(t, os.Chmod(r.lock.Name(), 0644))
			case "file":
				must(t, os.Chmod(path, 0644))
			case "hardlink":
				must(t, os.Link(path, path+".link"))
			case "symlink", "link-lock", "link-dir", "link-root":
				if kind == "link-dir" {
					path = filepath.Dir(path)
				}

				if kind == "link-root" {
					path = root
				}

				if kind == "link-lock" {
					path = r.lock.Name()
				}

				must(t, os.Rename(path, path+".old"))
				must(t, os.Symlink(path+".old", path))

				defer func() { must(t, os.Remove(path)); must(t, os.Rename(path+".old", path)) }()
			case "oversize":
				must(t, os.Truncate(path, 1025))
			case "malformed":
				must(t, os.WriteFile(path, []byte(token), 0600))
			case "modified":
				must(t, modifyToken(path, token))
			case "owner":
				if os.Geteuid() != 0 {
					info, err := os.Stat(path)
					must(t, err)

					if privateMode(info, uint32(os.Geteuid())+1, false) {
						t.Fatal("accepted different uid")
					}

					return
				}

				must(t, os.Chown(path, 1, -1))
			case "acl":
				if runtime.GOOS != "darwin" {
					t.Skip("macOS extended ACL")
				}

				must(t, exec.Command("chmod", "+a", "everyone allow read", path).Run())
			}

			if b, err := Read(root, "test"); err == nil || b.Token != "" || strings.Contains(err.Error(), token) {
				t.Fatal("unsafe or unredacted discovery")
			}
		})
	}
}

func modifyToken(path, token string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}

	return os.WriteFile(path, []byte(strings.Replace(string(data), token, rand.Text()+rand.Text(), 1)), 0600)
}

func TestPublisherProcess(t *testing.T) {
	root := os.Getenv("ALLOY_TEST_DISCOVERY_ROOT")
	if root == "" {
		return
	}

	l, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)

	defer l.Close()

	r := reserve(t, root, "work")
	must(t, r.Publish("http://"+l.Addr().String(), rand.Text()+rand.Text()))
	fmt.Println("ready")

	_, err = l.Accept()
	must(t, err)
}

func TestCrashAndReplacement(t *testing.T) {
	root := filepath.Join(t.TempDir(), "root")
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestPublisherProcess$")

	cmd.Env = append(os.Environ(), "ALLOY_TEST_DISCOVERY_ROOT="+root)
	stdout, err := cmd.StdoutPipe()
	must(t, err)

	cmd.Stderr = os.Stderr
	must(t, cmd.Start())

	defer func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()

	line, err := bufio.NewReader(stdout).ReadString('\n')
	must(t, err)

	if line != "ready\n" {
		t.Fatal("publisher not ready")
	}

	if _, err := Reserve(root, "work"); err == nil {
		t.Fatal("stole live name")
	}

	reserve(t, root, "other")
	b, err := Read(root, "work")
	must(t, err)
	must(t, cmd.Process.Kill())

	if cmd.Wait() == nil {
		t.Fatal("expected killed publisher")
	}

	l, err := net.Listen("tcp", strings.TrimPrefix(b.URL, "http://"))
	must(t, err)

	defer l.Close()

	if _, err := Read(root, "work"); err == nil {
		t.Fatal("accepted stale record")
	}

	// Suspend a successor immediately after acquiring the name, before
	// invalidation. Neither this lock nor other readers can revive the old file.
	base, err := prefix(root, "work", false)
	must(t, err)
	lock, err := openPrivate(base+".lock", os.O_RDWR)
	must(t, err)

	defer lock.Close()

	ok, err := tryLock(lock, true)
	must(t, err)

	if !ok {
		t.Fatal("lock survived crash")
	}

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 40 {
				got, err := Read(root, "work")
				if err == nil && (got.Token == b.Token || got.Generation == b.Generation) {
					t.Error("stale publication during replacement")
					return
				}
			}
		})
	}

	if _, err := Read(root, "work"); err == nil {
		t.Error("name lock revived stale record")
	}

	must(t, lock.Close())
	next := reserve(t, root, "work")
	must(t, next.Publish(endpoint, rand.Text()+rand.Text()))
	wg.Wait()

	got, err := Read(root, "work")
	must(t, err)

	if got.Generation != next.Generation() {
		t.Fatal("wrong generation")
	}

	must(t, l.(*net.TCPListener).SetDeadline(time.Now().Add(30*time.Millisecond)))

	if conn, err := l.Accept(); err == nil {
		conn.Close()
		t.Fatal("discovery contacted abandoned port")
	}
}
