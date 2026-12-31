package appservice

import (
	"errors"

	"github.com/tricknotes/merry-desktop/internal/i18n"
	"github.com/tricknotes/merry-desktop/internal/language"
	"github.com/tricknotes/merry-desktop/internal/settings"
)

// EventLanguage tells the windows to load again in another language. No data.
const EventLanguage = "language:changed"

// Language is what the windows speak (F-47).
type Language struct {
	Current i18n.Lang `json:"current"`
	// Chosen is "" while the language follows the computer.
	Chosen string `json:"chosen"`
}

func (s *Service) Language() (Language, error) {
	cur, err := s.Settings.Load()
	return Language{Current: i18n.Current(), Chosen: cur.Language}, err
}

// SetLanguage chooses the language and remembers it; "" follows the computer.
func (s *Service) SetLanguage(chosen string) error {
	if chosen != "" && chosen != string(i18n.Japanese) && chosen != string(i18n.English) {
		return errors.New(i18n.T("この言語には対応していません: ", "This language is not supported: ") + chosen)
	}
	if _, err := s.Settings.Update(func(v *settings.Settings) { v.Language = chosen }); err != nil {
		return err
	}
	language.Use(chosen)
	if s.OnLanguage != nil {
		s.OnLanguage()
	}
	s.emit(EventLanguage, nil)
	return nil
}
