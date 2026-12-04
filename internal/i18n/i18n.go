// Package i18n translates user-facing strings. English is the source language:
// strings are written in English in the code and looked up in a dictionary for other languages.
package i18n

import (
	"fmt"
	"sync/atomic"
)

// Language is a supported interface language.
type Language struct {
	Code string // "en", "ru"
	Name string // native name shown in the language picker
}

// Languages lists the supported interface languages; the first one is the default.
var Languages = []Language{
	{Code: "en", Name: "English"},
	{Code: "ru", Name: "Русский"},
}

var dictionaries = map[string]map[string]string{
	"ru": ru,
}

var current atomic.Value

func init() { current.Store("en") }

// Normalize returns a supported language code (English for anything unknown).
func Normalize(code string) string {
	for _, l := range Languages {
		if l.Code == code {
			return code
		}
	}
	return Languages[0].Code
}

// Set switches the interface language.
func Set(code string) { current.Store(Normalize(code)) }

// Current returns the active language code.
func Current() string { return current.Load().(string) }

// S translates a ready string (no formatting).
func S(s string) string {
	if dict, ok := dictionaries[Current()]; ok {
		if tr, ok := dict[s]; ok && tr != "" {
			return tr
		}
	}
	return s
}

// T translates a format string and applies fmt.Sprintf when arguments are given.
func T(format string, args ...any) string {
	format = S(format)
	if len(args) == 0 {
		return format
	}
	return fmt.Sprintf(format, args...)
}
