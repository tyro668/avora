package lmbp

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"unicode/utf8"
)

// DecodeJSON requires exactly one UTF-8 document and rejects duplicate
// members (including escaped spellings). At typed boundaries reject case
// aliases which encoding/json would otherwise map to a different wire key.
// Dynamic keys (model ids, tool schemas, etc.) remain case-sensitive.
func DecodeJSON(b []byte, out any) error {
	if !utf8.Valid(b) {
		return errors.New("invalid JSON encoding")
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err := scanValue(dec, reflect.TypeOf(out), 0); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("unexpected data after JSON document")
	}
	return json.Unmarshal(b, out)
}

func scanValue(d *json.Decoder, ty reflect.Type, depth int) error {
	if depth > 128 {
		return errors.New("JSON nesting too deep")
	}
	for ty != nil && ty.Kind() == reflect.Pointer {
		ty = ty.Elem()
	}
	v, err := d.Token()
	if err != nil {
		return err
	}
	switch v {
	case json.Delim('{'):
		keys := make(map[string]struct{})
		for d.More() {
			name, err := d.Token()
			if err != nil {
				return err
			}
			k, ok := name.(string)
			if !ok {
				return errors.New("invalid JSON field")
			}
			if _, dup := keys[k]; dup {
				return errors.New("duplicate JSON field")
			}
			keys[k] = struct{}{}
			var child reflect.Type
			if ty != nil {
				switch ty.Kind() {
				case reflect.Map:
					child = ty.Elem()
				case reflect.Struct:
					for i := 0; i < ty.NumField(); i++ {
						f := ty.Field(i)
						if !f.IsExported() {
							continue
						}
						field, _, _ := strings.Cut(f.Tag.Get("json"), ",")
						if field == "-" {
							continue
						}
						if field == "" {
							field = f.Name
						}
						if field == k {
							child = f.Type
							break
						}
						if strings.EqualFold(field, k) {
							return errors.New("non-canonical JSON field name")
						}
					}
				}
			}
			if err := scanValue(d, child, depth+1); err != nil {
				return err
			}
		}
	case json.Delim('['):
		var elem reflect.Type
		if ty != nil {
			switch {
			case ty == reflect.TypeOf(Content{}):
				elem = reflect.TypeOf(ContentPart{})
			case ty.Kind() == reflect.Slice || ty.Kind() == reflect.Array:
				elem = ty.Elem()
			}
		}
		for d.More() {
			if err := scanValue(d, elem, depth+1); err != nil {
				return err
			}
		}
	default:
		return nil
	}
	_, err = d.Token()
	return err
}
