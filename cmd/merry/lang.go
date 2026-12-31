package main

import (
	"flag"
	"fmt"

	"github.com/tricknotes/merry-desktop/internal/i18n"
	"github.com/tricknotes/merry-desktop/internal/language"
	"github.com/tricknotes/merry-desktop/internal/settings"
)

var langUsage = i18n.Lazy(`使い方: merry lang [ja | en | auto]

表示する言語を確かめるか、変えます。画面と共通の設定です。
auto は、この PC の設定に合わせます。日本語以外のときと、分からないときは、英語です。
`, `usage: merry lang [ja | en | auto]

Shows or changes the language. The window uses the same setting.
auto follows this computer: Japanese if it is set to that, or else English.
`)

// lang shows or changes the language (F-47).
func (a *app) lang(args []string) error {
	fs := flag.NewFlagSet("lang", flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprint(fs.Output(), langUsage) }
	if err := fs.Parse(args); err != nil {
		return err
	}
	switch {
	case fs.NArg() == 0:
	case fs.NArg() == 1 && (fs.Arg(0) == "ja" || fs.Arg(0) == "en" || fs.Arg(0) == "auto"):
		chosen := fs.Arg(0)
		if chosen == "auto" {
			chosen = ""
		}
		if _, err := a.store.Update(func(s *settings.Settings) { s.Language = chosen }); err != nil {
			return err
		}
		language.Use(chosen)
	default:
		return fmt.Errorf(i18n.T("ja、en、auto のどれかを指定してください\n\n%s", "Give ja, en or auto\n\n%s"), langUsage)
	}
	s, err := a.store.Load()
	if err != nil {
		return err
	}
	text := i18n.T("日本語", "English")
	if s.Language == "" {
		text += i18n.Paren(i18n.T("この PC の設定", "from this computer"))
	}
	fmt.Fprintln(a.out, text)
	return nil
}
