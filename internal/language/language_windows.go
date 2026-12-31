package language

import (
	"context"

	"golang.org/x/sys/windows"
)

func preferred(context.Context) string {
	tags, err := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME)
	if err != nil || len(tags) == 0 {
		return ""
	}
	return tags[0]
}
