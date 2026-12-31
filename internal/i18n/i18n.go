// Package i18n holds the language of what the user reads (F-47). Both texts
// stand next to each other in the code, so that a change to one is a change to
// the other. Logs, identifiers and errors that only developers see are English
// and do not go through it.
package i18n

import (
	"fmt"
	"sync/atomic"
)

// Lang is a language the app can speak.
type Lang string

const (
	Japanese Lang = "ja"
	English  Lang = "en"
)

var japanese atomic.Bool

// Set changes the language of everything that is made from now on. Until then
// it is English.
func Set(l Lang) { japanese.Store(l == Japanese) }

func Current() Lang {
	if japanese.Load() {
		return Japanese
	}
	return English
}

// T returns the text in the current language. A package variable must not hold
// the result: it is made before the language is known. Use Lazy or Error there.
func T(ja, en string) string { return Current().T(ja, en) }

// T returns the text in this language.
func (l Lang) T(ja, en string) string {
	if l == Japanese {
		return ja
	}
	return en
}

// Phrase is a text whose language is chosen when it is shown.
type Phrase struct{ ja, en string }

func Lazy(ja, en string) Phrase { return Phrase{ja, en} }

func (p Phrase) String() string { return T(p.ja, p.en) }

// Failure is an error to compare with, whose language is chosen when it is shown.
type Failure struct{ text Phrase }

func Error(ja, en string) error { return Failure{Lazy(ja, en)} }

func (f Failure) Error() string { return f.text.String() }

// Count is a number with an English noun: "1 day", "2 days".
func Count(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d %s", n, noun)
}

// Paren puts a remark in parentheses behind a text. English has a space before them.
func Paren(s string) string { return T("("+s+")", " ("+s+")") }
