package serverdefinition

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"
	"unicode/utf8"
)

// Error identifies a field without including input values, parser fragments,
// endpoint credentials, or unknown field names in diagnostics.
type Error struct {
	Path    string
	Message string
}

func (e *Error) Error() string { return e.Path + ": " + e.Message }

func invalid(path, message string) error {
	return &Error{Path: path, Message: message}
}

// Decode strictly reads one authored definition. It validates and expands an
// independent copy before returning, but retains presets in the authored value.
func Decode(r io.Reader) (Definition, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxBytes+1))
	if err != nil {
		return Definition{}, invalid("$", "cannot read definition")
	}

	if len(data) > MaxBytes || !utf8.Valid(data) {
		return Definition{}, invalid("$", "definition exceeds size limit or is not UTF-8")
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()

	value, err := readValue(decoder, "$", 0)
	if err != nil {
		return Definition{}, err
	}

	if _, err := decoder.Token(); err != io.EOF {
		return Definition{}, invalid("$", "expected exactly one JSON value")
	}

	if err := checkShape(value, reflect.TypeFor[Definition](), "$"); err != nil {
		return Definition{}, err
	}

	var definition Definition
	if err := json.Unmarshal(data, &definition); err != nil {
		return Definition{}, invalid("$", "invalid field type or number")
	}

	if _, err := definition.Resolve(); err != nil {
		return Definition{}, err
	}

	return definition, nil
}

func readValue(d *json.Decoder, path string, depth int) (any, error) {
	if depth > 64 {
		return nil, invalid(path, "definition is nested too deeply")
	}

	token, err := d.Token()
	if err != nil {
		return nil, invalid(path, "invalid JSON")
	}

	if token == nil {
		return nil, invalid(path, "null is not supported; omit optional fields")
	}

	switch token {
	case json.Delim('{'):
		object := make(map[string]any)

		for d.More() {
			key, err := d.Token()
			if err != nil {
				return nil, invalid(path, "invalid object")
			}

			name, ok := key.(string)
			if !ok {
				return nil, invalid(path, "invalid object key")
			}

			if _, exists := object[name]; exists {
				return nil, invalid(path, "duplicate object key")
			}

			// Do not echo arbitrary field names until the shape is validated.
			value, err := readValue(d, path, depth+1)
			if err != nil {
				return nil, err
			}

			object[name] = value
		}

		if end, err := d.Token(); err != nil || end != json.Delim('}') {
			return nil, invalid(path, "invalid object")
		}

		return object, nil
	case json.Delim('['):
		array := make([]any, 0)

		for d.More() {
			value, err := readValue(d, path, depth+1)
			if err != nil {
				return nil, err
			}

			array = append(array, value)
		}

		if end, err := d.Token(); err != nil || end != json.Delim(']') {
			return nil, invalid(path, "invalid array")
		}

		return array, nil
	default:
		if _, delimiter := token.(json.Delim); delimiter {
			return nil, invalid(path, "unexpected delimiter")
		}

		return token, nil
	}
}

// encoding/json accepts case-insensitive field names. Inspect the shape first
// so authored names are exact, including nested native option objects.
func checkShape(value any, typ reflect.Type, path string) error {
	if typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}

	switch typ.Kind() {
	case reflect.Struct:
		object, ok := value.(map[string]any)
		if !ok {
			return invalid(path, "expected object")
		}

		fields := make(map[string]reflect.Type)

		for i := range typ.NumField() {
			field := typ.Field(i)
			fields[strings.Split(field.Tag.Get("json"), ",")[0]] = field.Type
		}

		for _, name := range ordered(object) {
			field, ok := fields[name]
			if !ok {
				return invalid(path, "unknown field")
			}

			if text, ok := object[name].(string); ok && text == "" && typ != reflect.TypeFor[CodexOptions]() {
				return invalid(path+"."+name, "empty field is not supported; omit optional fields")
			}

			if err := checkShape(object[name], field, path+"."+name); err != nil {
				return err
			}
		}

		if typ == reflect.TypeFor[Auth]() {
			data, _ := json.Marshal(object)

			var auth Auth

			_ = json.Unmarshal(data, &auth)
			if err := checkAuthFields(auth, object, path); err != nil {
				return err
			}
		}

		if typ == reflect.TypeFor[Source]() && object["type"] == "managed" {
			if _, present := object["env"]; present {
				return invalid(path, "managed sources cannot select an environment reference")
			}
		}
	case reflect.Map:
		object, ok := value.(map[string]any)
		if !ok {
			return invalid(path, "expected named object")
		}

		for _, name := range ordered(object) {
			if !validName(name) {
				return invalid(path, "invalid entry name")
			}

			if err := checkShape(object[name], typ.Elem(), path+"."+name); err != nil {
				return err
			}
		}
	case reflect.Slice:
		array, ok := value.([]any)
		if !ok {
			return invalid(path, "expected array")
		}

		for i, item := range array {
			if err := checkShape(item, typ.Elem(), fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
	case reflect.String:
		if _, ok := value.(string); !ok {
			return invalid(path, "expected string")
		}
	case reflect.Bool:
		if _, ok := value.(bool); !ok {
			return invalid(path, "expected boolean")
		}
	case reflect.Int, reflect.Int64:
		number, ok := value.(json.Number)
		if !ok {
			return invalid(path, "expected integer")
		}

		if _, err := number.Int64(); err != nil {
			return invalid(path, "expected bounded integer")
		}
	}

	return nil
}
