package nodesession

import "fmt"

// ValidateName checks descriptive metadata, not an authenticated identity.
func ValidateName(name string) error {
	if len(name) == 0 || len(name) > 128 {
		return fmt.Errorf("node name must contain 1–128 ASCII letters, digits, dots, underscores, or hyphens")
	}

	for _, c := range name {
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-' {
			continue
		}

		return fmt.Errorf("invalid character in node name")
	}

	return nil
}

// ValidResourceName rejects path segment markers in addition to invalid names.
func ValidResourceName(name string) bool {
	return name != "." && name != ".." && ValidateName(name) == nil
}
