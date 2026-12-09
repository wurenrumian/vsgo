package app

// Test-only: mark this package's test binaries so settingsPath never
// touches the real user config unless VSGO_SETTINGS points elsewhere.
// (Other packages' test binaries are caught by runningUnderTest's
// argv[0] check in settings.go.)
func init() { underTest = true }
