// The command owns managed-server composition and private CLI configuration.
package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"alloy/harness"
	"alloy/internal/credentialstore"
	"alloy/internal/localstate"
	"alloy/internal/nodesession"
	"alloy/internal/serverdefinition"

	"github.com/gofrs/flock"
)

var alloyNames = []string{
	"Orichalcum", "Electrum", "Tumbaga", "Corinthian Bronze", "Hepatizon", "Shakudō", "Panchaloha", "Senkov", "Cantor", "Vitreloy", "Nitinol", "Invar", "Stellite", "Duralumin", "Alnico", "Aetherium", "Vantallium", "Nytherium", "Vaelith", "Aevium", "Zerith", "Orynth", "Veltrium", "Xytherion", "Kaelium", "Nexalith", "Theryx", "Veyronium", "Azrith", "Erythium", "Zynther", "Orvium", "Vexallium", "Aethrix", "Kytherium", "Nythral", "Zeralloy", "Vhalium", "Osmeryth", "Teralith", "Ilyrium",
}

type config struct {
	Name            string
	Account         string
	Definition      serverdefinition.Definition
	Resources       []string
	HarnessProfiles map[string]harness.Profile
	Nodes           []nodeRegistration
	KnownAuth       []string
}

type privateConfig struct {
	Version   int                `json:"version"`
	Name      string             `json:"name"`
	Account   string             `json:"account"`
	Nodes     []nodeRegistration `json:"nodes,omitempty"`
	KnownAuth []string           `json:"known_auth,omitempty"`
}

func suggestedName() string {
	var b [1]byte

	_, _ = rand.Read(b[:])

	return normalizeName(alloyNames[int(b[0])%len(alloyNames)])
}

func normalizeName(name string) string {
	name = strings.ToLower(name)
	name = strings.ReplaceAll(name, "ō", "o")

	return strings.ReplaceAll(name, " ", "-")
}

func privateDirectory(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}

	info, err := os.Lstat(path)
	if err != nil {
		return err
	}

	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return errors.New("Alloy directories must be private (0700), not symlinks")
	}

	return nil
}

func readConfig(root, name string) (config, error) {
	return readConfigFile(root, name, "server.json")
}

func readConfigFile(root, name, filename string) (config, error) {
	dir, err := localstate.Directory(root, name)
	if err != nil {
		return config{}, err
	}

	info, err := os.Lstat(dir)
	if err != nil {
		return config{}, err
	}

	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return config{}, errors.New("server directory must be private (0700), not a symlink")
	}

	data, err := credentialstore.ReadPrivateFile(filepath.Join(dir, "state.json"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return config{}, errors.New("private server identity missing; old CLI configurations are unsupported, recreate this server")
		}

		return config{}, err
	}

	var state privateConfig
	if err := json.Unmarshal(data, &state); err != nil || state.Version != 1 {
		return config{}, errors.New("invalid private server identity")
	}

	file, err := os.Open(filepath.Join(dir, filename))
	if err != nil {
		return config{}, err
	}
	defer file.Close()

	definition, err := serverdefinition.Decode(file)
	if err != nil {
		return config{}, cliFailure("definition_invalid", err.Error())
	}

	cfg := configFromDefinition(definition, state.Account)
	cfg.Nodes = state.Nodes
	cfg.KnownAuth = state.KnownAuth

	if cfg.Name != name || state.Name != name {
		return config{}, errors.New("server configuration name mismatch")
	}

	if nodesession.ValidateName(cfg.Account) != nil || cfg.Account == "." || cfg.Account == ".." {
		return config{}, errors.New("invalid private server credential namespace")
	}

	names, paths := map[string]bool{}, map[string]bool{}
	for _, registered := range cfg.Nodes {
		if nodesession.ValidateName(registered.Name) != nil || !filepath.IsAbs(registered.Directory) || names[registered.Name] || paths[registered.Directory] {
			return config{}, errors.New("invalid or duplicate node registration")
		}

		names[registered.Name], paths[registered.Directory] = true, true
	}

	return cfg, nil
}

func configFromDefinition(definition serverdefinition.Definition, account string) config {
	cfg := config{Name: definition.Name, Account: account, Definition: definition, Resources: sortedKeys(definition.Resources), HarnessProfiles: make(map[string]harness.Profile)}
	for name, profile := range definition.HarnessProfiles {
		cfg.HarnessProfiles[name] = nativeProfile(profile)
	}

	return cfg
}

// Node registration edits private metadata only, never the authored definition.
func localstateWriteConfig(root string, cfg config) error {
	dir, err := localstate.Directory(root, cfg.Name)
	if err != nil {
		return err
	}

	return localstate.WriteJSON(filepath.Join(dir, "state.json"), privateConfig{Version: 1, Name: cfg.Name, Account: cfg.Account, Nodes: cfg.Nodes, KnownAuth: cfg.KnownAuth})
}

// Track managed record IDs even after a declaration is removed, so explicit
// server deletion does not orphan credentials from older applied revisions.
func rememberAuth(root string, cfg config) error {
	ids := make(map[string]bool)
	for _, id := range cfg.KnownAuth {
		ids[id] = true
	}

	resolved, err := cfg.Definition.Resolve()
	if err != nil {
		return err
	}

	for name, resource := range resolved.Resources {
		auth := *resource.Auth

		id := resource.Kind + "/" + name
		if auth.Profile != "" {
			id, auth = auth.Profile, resolved.Auth[auth.Profile]
		}

		if auth.Mode == "none" || auth.Source != nil && auth.Source.Type == "environment" {
			continue
		}

		ids[id] = true
	}

	cfg.KnownAuth = sortedKeys(ids)

	return localstateWriteConfig(root, cfg)
}

func configs(root string) ([]config, error) {
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return []config{}, nil
	}

	if err != nil {
		return nil, err
	}

	result := make([]config, 0)

	locations, err := localstate.Locations(root)
	if err != nil {
		return nil, err
	}

	names := make(map[string]bool)

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}

		if _, err := os.Lstat(filepath.Join(root, entry.Name(), "server.json")); errors.Is(err, os.ErrNotExist) {
			continue
		}

		names[entry.Name()] = true
	}

	for name := range locations {
		names[name] = true
	}

	ordered := make([]string, 0, len(names))
	for name := range names {
		ordered = append(ordered, name)
	}

	sort.Strings(ordered)

	for _, name := range ordered {
		cfg, err := readConfig(root, name)
		if err != nil {
			if _, registeredPath := locations[name]; registeredPath && errors.Is(err, os.ErrNotExist) {
				// A project server may have been manually moved or its directory
				// removed before its registry entry. Prune only this stale pointer;
				// never remove any file or project directory.
				delete(locations, name)

				if writeErr := localstate.WriteJSON(filepath.Join(root, "locations.json"), locations); writeErr != nil {
					return nil, fmt.Errorf("server %q points to a missing directory and its location registry could not be repaired: %w", name, writeErr)
				}

				continue
			}

			return nil, err
		}

		result = append(result, cfg)
	}

	return result, nil
}

func lock(path string) (*flock.Flock, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}

	if err := f.Close(); err != nil {
		return nil, err
	}

	if _, err := credentialstore.ReadPrivateFile(path); err != nil {
		return nil, err
	}

	l := flock.New(path)
	if err := l.Lock(); err != nil {
		return nil, err
	}

	return l, nil
}
