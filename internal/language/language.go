// Package language finds the language of this computer (F-47).
package language

import (
	"context"
	"strings"
	"time"

	"github.com/tricknotes/merry-desktop/internal/i18n"
)

// Use speaks the language the user chose, or that of the computer if chosen
// is "".
func Use(chosen string) {
	if l := i18n.Lang(chosen); l == i18n.Japanese || l == i18n.English {
		i18n.Set(l)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	i18n.Set(pick(preferred(ctx)))
}

// pick returns Japanese for a tag such as "ja-JP" or "ja_JP.UTF-8". Everything
// else is English, also when the language is not known.
func pick(tag string) i18n.Lang {
	primary, _, _ := strings.Cut(strings.NewReplacer("_", "-", ".", "-", "@", "-").Replace(strings.TrimSpace(tag)), "-")
	if strings.EqualFold(primary, "ja") {
		return i18n.Japanese
	}
	return i18n.English
}

// fromEnv reads the locale as gettext does. It returns "" for the C locale,
// which says nothing about the language of the user.
// https://www.gnu.org/software/gettext/manual/html_node/Locale-Environment-Variables.html
func fromEnv(getenv func(string) string) string {
	locale := ""
	for _, name := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if locale = getenv(name); locale != "" {
			break
		}
	}
	if name, _, _ := strings.Cut(locale, "."); name == "" || name == "C" || name == "POSIX" {
		return ""
	}
	if first, _, _ := strings.Cut(getenv("LANGUAGE"), ":"); first != "" {
		return first
	}
	return locale
}
