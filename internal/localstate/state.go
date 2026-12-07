// Package localstate describes protected, same-user CLI server bindings.
package localstate

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"

	"alloy/internal/credentialstore"
)

var validName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,62}$`)

// Binding is private runtime state, never normal CLI output.
type Binding struct {
	URL          string `json:"url"`
	ControlURL   string `json:"control_url"`
	Token        string `json:"token"`
	ControlToken string `json:"control_token"`
}

func (b Binding) String() string { return "localstate.Binding{credentials:redacted}" }

func (b Binding) GoString() string { return b.String() }

func Root() (string, error) {
	if root := os.Getenv("ALLOY_HOME"); root != "" {
		return filepath.Abs(root)
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	return filepath.Join(home, ".alloy"), nil
}

func ValidateName(name string) error {
	if !validName.MatchString(name) {
		return errors.New("server name must be 1–63 ASCII letters, digits, hyphens or underscores, starting with a letter or digit")
	}

	switch name {
	case "list", "create", "help", "version", "_serve":
		return errors.New("server name is reserved by the CLI")
	}

	return nil
}

func Directory(root, name string) (string, error) {
	if err := ValidateName(name); err != nil {
		return "", err
	}

	locations, err := Locations(root)
	if err != nil {
		return "", err
	}

	if dir := locations[name]; dir != "" {
		return dir, nil
	}

	return filepath.Join(root, name), nil
}

// Locations lists explicitly created project servers. It is a local registry,
// not network discovery. Writers hold the CLI root lock.
func Locations(root string) (map[string]string, error) {
	data, err := credentialstore.ReadPrivateFile(filepath.Join(root, "locations.json"))
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{}, nil
	}

	if err != nil {
		return nil, err
	}

	var locations map[string]string
	if err := json.Unmarshal(data, &locations); err != nil {
		return nil, err
	}

	if locations == nil {
		locations = map[string]string{}
	}

	for name, dir := range locations {
		if ValidateName(name) != nil || !filepath.IsAbs(dir) {
			return nil, errors.New("invalid project server location")
		}
	}

	return locations, nil
}

func Read(root, name string) (Binding, error) {
	dir, err := Directory(root, name)
	if err != nil {
		return Binding{}, err
	}
	// Check every Alloy-owned ancestor rather than trusting loopback alone.
	for _, path := range []string{root, dir} {
		info, err := os.Lstat(path)
		if err != nil {
			return Binding{}, err
		}

		if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
			return Binding{}, errors.New("Alloy directories must be private (0700) and not symlinks")
		}
	}

	data, err := credentialstore.ReadPrivateFile(filepath.Join(dir, "runtime.json"))
	if err != nil {
		return Binding{}, err
	}

	var binding Binding
	if err := json.Unmarshal(data, &binding); err != nil {
		return Binding{}, err
	}

	if len(binding.Token) < 32 {
		return Binding{}, errors.New("invalid local server binding")
	}

	return binding, nil
}

func WriteJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}

	return credentialstore.WritePrivateFile(path, append(data, '\n'))
}
