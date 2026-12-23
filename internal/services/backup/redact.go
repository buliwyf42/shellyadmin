package backup

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
)

// RedactTemplateSecrets returns template JSON with every pass / password /
// secret / ha1 value replaced by the redaction marker — the same rule the
// redacted backup export applies. Non-JSON content comes back unchanged.
// Used by the MCP get_template tool, which must not hand device, Wi-Fi or
// MQTT passwords to the token holder or the model context.
func RedactTemplateSecrets(content string) string {
	return redactTemplateSecrets(content)
}

// restoreTemplateSecrets replaces every redaction marker in incoming with the
// value stored at the same place in current. A marker without a stored
// counterpart stays, so validation.Template rejects it. Content without a
// marker comes back byte-identical.
func restoreTemplateSecrets(incoming, current string) (string, error) {
	if !strings.Contains(incoming, redactedMarker) || current == "" {
		return incoming, nil
	}
	incomingBody, err := decodeTemplate(incoming)
	if err != nil {
		return "", err
	}
	currentBody, err := decodeTemplate(current)
	if err != nil {
		// A stored template that does not parse has nothing to restore from.
		return incoming, nil
	}
	encoded, err := json.MarshalIndent(restoreSecretValue(incomingBody, currentBody), "", "  ")
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

// decodeTemplate keeps numbers verbatim; float64 would round large integers.
func decodeTemplate(content string) (map[string]any, error) {
	if !json.Valid([]byte(content)) {
		return nil, errors.New("invalid json")
	}
	decoder := json.NewDecoder(bytes.NewReader([]byte(content)))
	decoder.UseNumber()
	var body map[string]any
	err := decoder.Decode(&body)
	return body, err
}

func restoreSecretValue(incoming, current any) any {
	switch typed := incoming.(type) {
	case map[string]any:
		stored, ok := current.(map[string]any)
		if !ok {
			return incoming
		}
		for key, child := range typed {
			storedChild, exists := stored[key]
			if !exists {
				continue
			}
			if child == any(redactedMarker) && looksSecretKey(strings.ToLower(strings.TrimSpace(key))) {
				typed[key] = storedChild
				continue
			}
			typed[key] = restoreSecretValue(child, storedChild)
		}
	case []any:
		// List entries have no name. Restore only where the entry is otherwise
		// unchanged, so a reordered list cannot hand a secret to another entry.
		stored, ok := current.([]any)
		if !ok {
			return incoming
		}
		for i, child := range typed {
			if i < len(stored) && reflect.DeepEqual(child, redactSecretValue(stored[i])) {
				typed[i] = stored[i]
			}
		}
	}
	return incoming
}
