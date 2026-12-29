// Package i18n picks between the two interface languages.
package i18n

import (
	"os"
	"strings"
)

// Lang is "en" or "es".
var Lang = Detect()

// Detect reads the language from the environment.
func Detect() string {
	for _, k := range []string{"MARKLESSX_LANG", "LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := strings.ToLower(os.Getenv(k)); v != "" {
			if strings.HasPrefix(v, "es") {
				return "es"
			}
			return "en"
		}
	}
	return "en"
}

// T returns the text for the current language.
func T(en, es string) string {
	if Lang == "es" {
		return es
	}
	return en
}
