package backend

import (
	"bytes"
	"encoding/json"
	"errors"
)

// A closed schema can carry arbitrary tool objects as key/value entries. Strings
// (including scripts) stay ordinary JSON values throughout the model's response.
const argumentFieldDefinitions = `{
  "argumentObject": {
    "type":"object","additionalProperties":false,"required":["fields"],
    "properties":{"fields":{"type":"array","items":{
      "type":"object","additionalProperties":false,"required":["key","value"],
      "properties":{"key":{"type":"string"},"value":{"$ref":"#/$defs/argumentValue"}}
    }}}
  },
  "argumentValue":{"anyOf":[
    {"type":"string"},{"type":"number"},{"type":"boolean"},{"type":"null"},
    {"type":"array","items":{"$ref":"#/$defs/argumentValue"}},
    {"$ref":"#/$defs/argumentObject"}
  ]}
}`

func decodeFieldArguments(raw json.RawMessage) (json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var object map[string]any
	if err := decoder.Decode(&object); err != nil {
		return nil, errors.New("expected an object with fields")
	}
	args, err := decodeArgumentObject(object)
	if err != nil {
		return nil, err
	}
	return json.Marshal(args)
}

func decodeArgumentObject(object map[string]any) (map[string]any, error) {
	fields, ok := object["fields"].([]any)
	if !ok || len(object) != 1 {
		return nil, errors.New("expected a fields array")
	}
	args := make(map[string]any, len(fields))
	for _, entry := range fields {
		field, _ := entry.(map[string]any)
		key, hasKey := field["key"].(string)
		value, hasValue := field["value"]
		if len(field) != 2 || !hasKey || !hasValue {
			return nil, errors.New("expected a field with a string key and a value")
		}
		if _, duplicate := args[key]; duplicate {
			return nil, errors.New("duplicate field key")
		}
		decoded, err := decodeArgumentValue(value)
		if err != nil {
			return nil, err
		}
		args[key] = decoded
	}
	return args, nil
}

func decodeArgumentValue(value any) (any, error) {
	switch v := value.(type) {
	case map[string]any:
		return decodeArgumentObject(v)
	case []any:
		for i, item := range v {
			decoded, err := decodeArgumentValue(item)
			if err != nil {
				return nil, err
			}
			v[i] = decoded
		}
	}
	return value, nil
}
