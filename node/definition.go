package node

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"alloy/internal/nodesession"

	"gopkg.in/yaml.v3"
)

// Definition describes a node project, not permission to execute or access a
// server. Run is optional launch metadata, not authorization to execute code.
type Definition struct {
	Name string         `yaml:"name" json:"name"`
	Run  *RunDefinition `yaml:"run,omitempty" json:"run,omitempty"`
}

// RunDefinition specifies an argument vector, never an implicit shell command.
type RunDefinition struct {
	Command []string `yaml:"command" json:"command"`
}

// LoadDefinition reads a single bounded YAML definition without connecting or
// executing code. The source file need not be private, but must be regular.
func LoadDefinition(path string) (Definition, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return Definition{}, err
	}

	if !info.Mode().IsRegular() || info.Size() > 16<<10 {
		return Definition{}, errors.New("node definition must be a regular YAML file no larger than 16 KiB")
	}

	f, err := os.Open(path)
	if err != nil {
		return Definition{}, err
	}
	defer f.Close()

	decoder := yaml.NewDecoder(io.LimitReader(f, (16<<10)+1))
	decoder.KnownFields(true)

	var raw struct {
		Name yaml.Node `yaml:"name"`
		Run  *struct {
			Command []yaml.Node `yaml:"command"`
		} `yaml:"run"`
	}
	if err := decoder.Decode(&raw); err != nil {
		return Definition{}, fmt.Errorf("read node definition: %w", err)
	}

	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return Definition{}, errors.New("node definition must contain exactly one YAML document")
	}

	if raw.Name.Kind != yaml.ScalarNode || raw.Name.Tag != "!!str" {
		return Definition{}, errors.New("node definition name must be a string")
	}

	definition := Definition{Name: raw.Name.Value}
	if raw.Run != nil {
		if len(raw.Run.Command) == 0 {
			return Definition{}, errors.New("run.command must be a nonempty argument list")
		}

		definition.Run = &RunDefinition{}
		for _, arg := range raw.Run.Command {
			if arg.Kind != yaml.ScalarNode || arg.Tag != "!!str" || strings.ContainsRune(arg.Value, 0) {
				return Definition{}, errors.New("run.command arguments must be strings without NUL bytes")
			}

			definition.Run.Command = append(definition.Run.Command, arg.Value)
		}

		if strings.TrimSpace(definition.Run.Command[0]) == "" {
			return Definition{}, errors.New("run.command executable must not be empty")
		}
	}

	if err := nodesession.ValidateName(definition.Name); err != nil {
		return Definition{}, err
	}

	return definition, nil
}
