package fc

import "strings"

// ValidID reports whether id is a legal Firecracker device id:
// alphanumeric + underscore only. Hyphens (api-data) are rejected
// by Firecracker with a 400 at boot, so koto sanitizes every user
// device id (api-data -> api_data) instead of rejecting it.
func ValidID(id string) bool {
	if id == "" {
		return false
	}
	for _, r := range id {
		if r != '_' && (r < '0' || r > '9') && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') {
			return false
		}
	}
	return true
}

// SanitizeID maps a user id to a legal Firecracker device id:
// every invalid rune becomes '_'. Empty becomes "dev".
func SanitizeID(id string) string {
	var b strings.Builder
	for _, r := range id {
		if r == '_' || (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "dev"
	}
	return b.String()
}
