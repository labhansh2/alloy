package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"alloy/internal/credentialstore"
	"alloy/internal/localstate"
)

type managerRunner func(context.Context, string, ...string) error

type serviceSpec struct {
	Manager, Label, Path, Domain string
	Contents                     []byte
}

type serviceManager struct {
	spec serviceSpec
	run  managerRunner
}

func systemdQuote(value string) string {
	value = strings.ReplaceAll(value, "%", "%%")
	value = strings.ReplaceAll(value, "\\", "\\\\")
	value = strings.ReplaceAll(value, "\"", "\\\"")

	return "\"" + value + "\""
}

func serviceDefinition(goos, home, root, executable, server string, uid int) (serviceSpec, error) {
	if err := localstate.ValidateName(server); err != nil {
		return serviceSpec{}, err
	}

	for _, value := range []string{home, root, executable} {
		if !filepath.IsAbs(value) || !utf8.ValidString(value) || strings.IndexFunc(value, unicode.IsControl) >= 0 {
			return serviceSpec{}, errors.New("service paths must be absolute UTF-8 without control characters")
		}
	}

	digest := sha256.Sum256([]byte(root))
	id := hex.EncodeToString(digest[:8])
	logPath := filepath.Join(root, "supervisor.log")

	switch goos {
	case "darwin":
		label := "dev.alloy.server." + id
		x := func(value string) string {
			var b bytes.Buffer

			_ = xml.EscapeText(&b, []byte(value))

			return b.String()
		}
		contents := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>%s</string>
<key>ProgramArguments</key><array><string>%s</string><string>_supervise</string><string>%s</string></array>
<key>EnvironmentVariables</key><dict><key>ALLOY_HOME</key><string>%s</string><key>HOME</key><string>%s</string></dict>
<key>RunAtLoad</key><true/><key>KeepAlive</key><true/>
<key>ThrottleInterval</key><integer>5</integer>
<key>ExitTimeOut</key><integer>20</integer>
<key>Umask</key><integer>63</integer>
<key>StandardOutPath</key><string>%s</string>
<key>StandardErrorPath</key><string>%s</string>
</dict></plist>
`, x(label), x(executable), x(server), x(root), x(home), x(logPath), x(logPath))

		return serviceSpec{Manager: "launchd", Label: label, Path: filepath.Join(home, "Library", "LaunchAgents", label+".plist"), Domain: "gui/" + strconv.Itoa(uid), Contents: []byte(contents)}, nil
	case "linux":
		label := "alloy-" + id + ".service"
		// ExecStart expands dollar expressions even inside quotes. Environment
		// entries do not; executable/root paths must remain literal in both.
		execQuote := func(value string) string { return systemdQuote(strings.ReplaceAll(value, "$", "$$")) }
		contents := fmt.Sprintf(`[Unit]
Description=Alloy personal intelligence server

[Service]
Type=simple
ExecStart=%s _supervise %s
Environment=%s
Environment=%s
Restart=always
RestartSec=5
TimeoutStopSec=25
KillMode=control-group
UMask=0077

[Install]
WantedBy=default.target
`, execQuote(executable), server, systemdQuote("ALLOY_HOME="+root), systemdQuote("HOME="+home))

		return serviceSpec{Manager: "systemd", Label: label, Path: filepath.Join(home, ".config", "systemd", "user", label), Contents: []byte(contents)}, nil
	default:
		return serviceSpec{}, errors.New("startup services are supported on macOS and Linux only")
	}
}

func newServiceManager(root, executable, server string, runner managerRunner) (serviceManager, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return serviceManager{}, err
	}

	spec, err := serviceDefinition(runtime.GOOS, home, root, executable, server, os.Getuid())
	if err != nil {
		return serviceManager{}, err
	}

	if runtime.GOOS == "linux" && os.Getenv("XDG_CONFIG_HOME") != "" {
		base := os.Getenv("XDG_CONFIG_HOME")
		if !filepath.IsAbs(base) || !utf8.ValidString(base) || strings.IndexFunc(base, unicode.IsControl) >= 0 {
			return serviceManager{}, errors.New("XDG_CONFIG_HOME must be an absolute service directory without control characters")
		}

		spec.Path = filepath.Join(base, "systemd", "user", spec.Label)
		spec.Contents = bytes.Replace(spec.Contents, []byte("[Service]\n"), []byte("[Service]\nEnvironment="+systemdQuote("XDG_CONFIG_HOME="+base)+"\n"), 1)
	}

	if runner == nil {
		runner = runServiceCommand
	}

	return serviceManager{spec: spec, run: runner}, nil
}

func (m serviceManager) logs(root string) string {
	if m.spec.Manager == "systemd" {
		return "journalctl --user -u " + m.spec.Label
	}

	return filepath.Join(root, "supervisor.log")
}

func runServiceCommand(ctx context.Context, program string, args ...string) error {
	// Never include command output: user-manager environments may contain secrets.
	if err := exec.CommandContext(ctx, program, args...).Run(); err != nil {
		return fmt.Errorf("%s %s failed; check your signed-in user service manager", program, args[0])
	}

	return nil
}

func (m serviceManager) probe(ctx context.Context) error {
	if m.spec.Manager == "launchd" {
		return m.run(ctx, "launchctl", "print", m.spec.Domain)
	}

	return m.run(ctx, "systemctl", "--user", "show-environment")
}

func (m serviceManager) active(ctx context.Context) bool {
	if m.spec.Manager == "launchd" {
		return m.run(ctx, "launchctl", "print", m.spec.Domain+"/"+m.spec.Label) == nil
	}

	return m.run(ctx, "systemctl", "--user", "is-active", "--quiet", m.spec.Label) == nil
}

func (m serviceManager) load(ctx context.Context) error {
	if m.spec.Manager == "launchd" {
		if m.active(ctx) {
			if err := m.run(ctx, "launchctl", "bootout", m.spec.Domain+"/"+m.spec.Label); err != nil {
				return err
			}
		}

		if err := m.run(ctx, "launchctl", "enable", m.spec.Domain+"/"+m.spec.Label); err != nil {
			return err
		}

		return m.run(ctx, "launchctl", "bootstrap", m.spec.Domain, m.spec.Path)
	}

	if err := m.run(ctx, "systemctl", "--user", "daemon-reload"); err != nil {
		return err
	}

	if err := m.run(ctx, "systemctl", "--user", "enable", m.spec.Label); err != nil {
		return err
	}

	return m.run(ctx, "systemctl", "--user", "restart", m.spec.Label)
}

func (m serviceManager) unload(ctx context.Context) error {
	if m.spec.Manager == "launchd" {
		if !m.active(ctx) {
			return nil
		}

		return m.run(ctx, "launchctl", "bootout", m.spec.Domain+"/"+m.spec.Label)
	}

	return m.run(ctx, "systemctl", "--user", "disable", "--now", m.spec.Label)
}

func serviceDigest(contents []byte) string {
	digest := sha256.Sum256(contents)
	return hex.EncodeToString(digest[:])
}

func (m serviceManager) checkFile(expectedDigest string) error {
	data, err := credentialstore.ReadPrivateFile(m.spec.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}

	if err != nil {
		return err
	}

	if expectedDigest == "" || serviceDigest(data) != expectedDigest {
		return errors.New("startup service file already exists or was edited; preserve/move it before reinstalling")
	}

	return nil
}

func (m serviceManager) write() error {
	if err := os.MkdirAll(filepath.Dir(m.spec.Path), 0755); err != nil {
		return err
	}

	return credentialstore.WritePrivateFile(m.spec.Path, m.spec.Contents)
}
