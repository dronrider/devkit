package main

import "testing"

func TestCodexProfileOption(t *testing.T) {
	for _, option := range []string{
		"-p",
		"-pwork-profile",
		"-p=work-profile",
		"--profile",
		"--profile=work-profile",
	} {
		if !codexProfileOption(option) {
			t.Errorf("supported profile option %q was not recognized", option)
		}
	}

	for _, option := range []string{
		"",
		"profile",
		"-P",
		"-Pworkspace",
		"-C",
		"--permission-profile",
		"--profiled=work-profile",
		"--model",
	} {
		if codexProfileOption(option) {
			t.Errorf("unrelated option %q was recognized as a configuration profile", option)
		}
	}
}
