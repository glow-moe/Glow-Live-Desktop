package lang

import "golang.org/x/sys/windows"

// System is the languages this PC is set to show, the first one first.
func System() []string {
	l, err := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME)
	if err != nil {
		return nil
	}
	return l
}
