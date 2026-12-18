//go:build !linux

package menu

import "context"

func (m *Menu) liveChoice(context.Context, *dashboard) (string, error) { return "classic", nil }

func (m *Menu) optionPicker() (string, bool) { return "", false }
