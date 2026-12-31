package appservice

import (
	"path/filepath"
	"testing"

	"github.com/tricknotes/merry-desktop/internal/i18n"
	"github.com/tricknotes/merry-desktop/internal/settings"
)

func TestSetLanguage(t *testing.T) {
	defer i18n.Set(i18n.Current())
	var events []string
	store := &settings.Store{Path: filepath.Join(t.TempDir(), "settings.json")}
	s := New(nil, store, func(name string, _ any) { events = append(events, name) })
	relabelled := 0
	s.OnLanguage = func() { relabelled++ }

	for _, lang := range []i18n.Lang{i18n.Japanese, i18n.English} {
		if err := s.SetLanguage(string(lang)); err != nil {
			t.Fatal(err)
		}
		got, err := s.Language()
		if err != nil || got.Current != lang || got.Chosen != string(lang) {
			t.Errorf("Language() = %+v, %v after choosing %s", got, err, lang)
		}
		if saved, _ := (&settings.Store{Path: store.Path}).Load(); saved.Language != string(lang) {
			t.Errorf("saved %q, want %q", saved.Language, lang)
		}
	}
	if err := s.SetLanguage("fr"); err == nil {
		t.Error("fr was accepted")
	}
	if len(events) != 2 || events[0] != EventLanguage || relabelled != 2 {
		t.Errorf("events %v, relabelled %d times", events, relabelled)
	}

	t.Setenv("LC_ALL", "ja_JP.UTF-8")
	t.Setenv("LANGUAGE", "")
	if err := s.SetLanguage(""); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Language(); got.Chosen != "" {
		t.Errorf("chosen %q after going back to the computer's", got.Chosen)
	}
}
