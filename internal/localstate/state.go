// Package localstate owns private same-user discovery and local paths.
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

func WriteJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}

	return credentialstore.WritePrivateFile(path, append(data, '\n'))
}
