// Package stdio connects one stateful MCP session to a server-owned process.
package stdio

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	native "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Command is immutable after registration. Only the operator chooses the
// executable, arguments, working directory and child environment.
type Command struct {
	path string
	args []string
	cwd  string
	env  map[string]string
}

var variable = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

func Compile(command string, args []string, cwd string, env map[string]string) (*Command, error) {
	if command == "" || strings.ContainsRune(command, 0) || (cwd != "" && (!filepath.IsAbs(cwd) || strings.ContainsRune(cwd, 0))) {
		return nil, errors.New("stdio requires a command and an absolute working directory when specified")
	}

	for _, arg := range args {
		if strings.ContainsRune(arg, 0) {
			return nil, errors.New("invalid stdio argument")
		}
	}
	// Resolve once using the embedding process's trusted PATH. Reject relative
	// executables so changing Cwd cannot change what gets launched.
	path, err := exec.LookPath(command)
	if err != nil || !filepath.IsAbs(path) {
		return nil, errors.New("stdio executable unavailable; use an absolute path or a trusted PATH command")
	}

	c := &Command{path: path, args: slices.Clone(args), cwd: cwd, env: make(map[string]string)}
	for key, source := range env {
		if !variable.MatchString(key) || !variable.MatchString(source) {
			return nil, errors.New("stdio environment requires valid names and explicit environment sources")
		}

		c.env[key] = source
	}

	return c, nil
}

func (c *Command) Start(ctx context.Context) (*Session, error) {
	cmd := exec.Command(c.path, c.args...)
	cmd.Dir = c.cwd

	var err error

	cmd.Env, err = childEnvironment(c.env)
	if err != nil {
		return nil, err
	}

	prepare(cmd)
	// Own both pipe ends explicitly: Wait may return as soon as the child
	// exits, even if the reader is still draining or a descendant holds stdout.
	in, writer, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer in.Close()

	reader, out, err := os.Pipe()
	if err != nil {
		writer.Close()
		return nil, err
	}
	defer out.Close()

	cmd.Stdin, cmd.Stdout = in, out
	// nil stderr discards diagnostics, which may contain credentials.
	transport := &native.IOTransport{Reader: reader, Writer: writer}

	conn, err := transport.Connect(ctx)
	if err != nil {
		reader.Close()
		writer.Close()

		return nil, err
	}

	if err := ctx.Err(); err != nil {
		conn.Close()
		return nil, err
	}

	if err := cmd.Start(); err != nil {
		conn.Close()
		return nil, err
	}

	s := newSession(conn)
	go s.supervise(cmd)

	return s, nil
}

func childEnvironment(bindings map[string]string) ([]string, error) {
	values := make(map[string]string, len(bindings)+3)

	if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
		values["HOME"] = home
		if os.PathSeparator == '\\' {
			values["USERPROFILE"] = home
		}
	}

	if path := trustedPath(os.Getenv("PATH")); path != "" {
		values["PATH"] = path
	}

	for key, source := range bindings {
		value, ok := os.LookupEnv(source)
		if !ok {
			return nil, fmt.Errorf("missing stdio environment binding: child variable %q references unset server variable %q", key, source)
		}

		values[key] = value
	}

	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}

	slices.Sort(keys)

	env := make([]string, 0, len(values))
	for _, key := range keys {
		env = append(env, key+"="+values[key])
	}

	return env, nil
}

// trustedPath gives children the server's executable search path without
// allowing empty or relative entries to resolve commands from the child Cwd.
func trustedPath(path string) string {
	seen := make(map[string]bool)
	dirs := make([]string, 0)

	for _, dir := range filepath.SplitList(path) {
		if dir == "" || !filepath.IsAbs(dir) {
			continue
		}

		dir = filepath.Clean(dir)
		if seen[dir] {
			continue
		}

		seen[dir] = true
		dirs = append(dirs, dir)
	}

	return strings.Join(dirs, string(os.PathListSeparator))
}

func (s *Session) supervise(cmd *exec.Cmd) {
	defer close(s.done)

	exited := make(chan struct{})

	go func() {
		_ = cmd.Wait()

		close(exited)
	}()

	readDone := make(chan struct{})

	go func() {
		defer close(readDone)
		defer s.Stop()

		s.read()
	}()

	select {
	case <-exited:
		s.Stop()
	case <-s.ctx.Done():
	}

	_ = s.conn.Close()

	select {
	case <-exited:
	case <-time.After(500 * time.Millisecond):
		_ = cmd.Process.Kill()

		<-exited
	}
	// Also terminate descendants left behind by launchers on Unix.
	cleanup(cmd)
	<-readDone
}
