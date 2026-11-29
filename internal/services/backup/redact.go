package backup

// RedactTemplateSecrets returns template JSON with every pass / password /
// secret / ha1 value replaced by the redaction marker — the same rule the
// redacted backup export applies. Non-JSON content comes back unchanged.
// Used by the MCP get_template tool, which must not hand device, Wi-Fi or
// MQTT passwords to the token holder or the model context.
func RedactTemplateSecrets(content string) string {
	return redactTemplateSecrets(content)
}
