package loader

import (
	"strings"
)

const (
	SE      = "se:"
	Hid     = "standalone:defilade_zh"
	Trainer = "standalone:defilade_solo_trainer"
)
const DFL = "dfl"

// Namespace SE identifiers so existing DFL records and source IDs remain unchanged.
func IsSE(id string) bool    { return strings.HasPrefix(id, SE) }
func RawID(id string) string { return strings.TrimPrefix(id, SE) }
func IsCore(id string) bool  { return id == DFL || id == SE }
func For(id string) string {
	if id == Hid || id == Trainer {
		return id
	}
	if IsSE(id) {
		return SE
	}
	return DFL
}
func Category(id string) string {
	switch id {
	case Hid:
		return "Hid汉化"
	case Trainer:
		return "其他"
	}
	if IsSE(id) {
		return "DefiladeSE"
	}
	return "DFL"
}
