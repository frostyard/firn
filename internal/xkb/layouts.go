// Package xkb provides display names for the keyboard pickers. A name is
// never a keymap or a promise that the live installer can apply one.
package xkb

import "slices"

// Layout pairs a recipe identifier with the name shown in the picker.
type Layout struct {
	Spec string
	Name string
}

var common = []Layout{
	{"us", "English (US)"},
	{"us:intl", "English (US, international)"},
	{"gb", "English (UK)"},
	{"de", "German"},
	{"de:nodeadkeys", "German (no dead keys)"},
	{"fr", "French"},
	{"es", "Spanish"},
	{"it", "Italian"},
	{"pt", "Portuguese"},
	{"br", "Portuguese (Brazil)"},
	{"nl", "Dutch"},
	{"pl", "Polish"},
	{"se", "Swedish"},
	{"no", "Norwegian"},
	{"dk", "Danish"},
	{"fi", "Finnish"},
	{"cz", "Czech"},
	{"jp", "Japanese"},
	{"ru", "Russian"},
}

// Common returns the default suggestions when not reading XKB's rules file.
func Common() []Layout { return slices.Clone(common) }
