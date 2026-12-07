package secret

// System returns the Secret Service through secret-tool. run nil means Run.
func System(run Runner) (Store, error) {
	if run == nil {
		run = Run
	}
	return secretService{run: run}, nil
}
