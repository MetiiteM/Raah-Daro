package menu

// secretLine reads a sensitive line (password/passphrase) using the menu reader.
// Full no-echo terminal input ships with the Phase 2 clean-slate CLI.
func (m *Menu) secretLine(label string) (string, error) {
	return m.promptLine(label, "")
}

// bundlePassword prompts for an optional backup archive passphrase.
func (m *Menu) bundlePassword() (string, error) {
	return m.promptLine("Backup passphrase (blank for none)", "")
}
