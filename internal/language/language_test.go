package language

import (
	"testing"

	"github.com/tricknotes/merry-desktop/internal/i18n"
)

func TestPick(t *testing.T) {
	for tag, want := range map[string]i18n.Lang{
		"ja": i18n.Japanese, "ja-JP": i18n.Japanese, "ja_JP.UTF-8": i18n.Japanese, "JA-jp": i18n.Japanese,
		"en-US": i18n.English, "en_GB.UTF-8": i18n.English,
		"": i18n.English, "fr-FR": i18n.English, "jam": i18n.English, "jav-ID": i18n.English,
	} {
		if got := pick(tag); got != want {
			t.Errorf("pick(%q) = %s, want %s", tag, got, want)
		}
	}
}

func TestFromEnv(t *testing.T) {
	for _, tc := range []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{"LANG": "ja_JP.UTF-8"}, "ja_JP.UTF-8"},
		{map[string]string{"LANG": "ja_JP.UTF-8", "LC_MESSAGES": "en_US.UTF-8"}, "en_US.UTF-8"},
		{map[string]string{"LANG": "ja_JP.UTF-8", "LC_ALL": "C.UTF-8"}, ""},
		{map[string]string{"LANG": "en_US.UTF-8", "LANGUAGE": "ja:en"}, "ja"},
		{map[string]string{"LANG": "C.UTF-8", "LANGUAGE": "ja"}, ""},
		{map[string]string{"LANG": "POSIX"}, ""},
		{nil, ""},
	} {
		if got := fromEnv(func(k string) string { return tc.env[k] }); got != tc.want {
			t.Errorf("fromEnv(%v) = %q, want %q", tc.env, got, tc.want)
		}
	}
}

func TestFirstOfList(t *testing.T) {
	for out, want := range map[string]string{
		"(\n    \"ja-JP\",\n    \"en-JP\"\n)\n": "ja-JP",
		"(\n    en,\n    ja\n)\n":               "en",
		"(\n)\n":                                "",
	} {
		if got := firstOfList(out); got != want {
			t.Errorf("firstOfList(%q) = %q, want %q", out, got, want)
		}
	}
}

func TestFromRegistry(t *testing.T) {
	const machine = "\r\nHKEY_CURRENT_USER\\Control Panel\\Desktop\\MuiCached\r\n    MachinePreferredUILanguages    REG_MULTI_SZ    ja-JP\r\n"
	const user = "\r\nHKEY_CURRENT_USER\\Control Panel\\Desktop\r\n    PreferredUILanguages    REG_MULTI_SZ    en-US\\0ja-JP\r\n"
	for out, want := range map[string]string{machine: "ja-JP", user + machine: "en-US", machine + user: "en-US", "": ""} {
		if got := fromRegistry(out); got != want {
			t.Errorf("fromRegistry(%q) = %q, want %q", out, got, want)
		}
	}
}
