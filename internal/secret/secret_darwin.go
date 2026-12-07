package secret

// System returns the macOS login keychain, with ax's own entries framed so
// security(1) carries them whole. run nil means Run.
func System(run Runner) (Store, error) {
	if run == nil {
		run = Run
	}
	return framed{raw: keychain{run: run}}, nil
}
