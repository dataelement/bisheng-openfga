package xugu

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

var errUnsafeDSNOverride = errors.New("cannot safely override Xugu DSN credentials")

// OverrideDSNCredentials rewrites User and PWD in a semicolon-separated Xugu DSN.
// An empty argument leaves that credential untouched; with neither argument set,
// even opaque driver syntax is passed through unchanged. No escaping is assumed.
func OverrideDSNCredentials(dsn, username, password string) (string, error) {
	if username == "" && password == "" {
		return dsn, nil
	}
	if !plainDSNValue(username) || !plainDSNValue(password) ||
		strings.TrimSpace(username) != username || strings.TrimSpace(password) != password {
		return "", errUnsafeDSNOverride
	}

	fields := strings.Split(dsn, ";")
	var seenUser, seenPWD bool
	for i, field := range fields {
		if field == "" {
			continue
		}
		key, value, ok := strings.Cut(field, "=")
		if !ok || !plainDSNKey(key) || !plainDSNValue(value) {
			return "", errUnsafeDSNOverride
		}
		switch {
		case strings.EqualFold(key, "User"):
			if seenUser {
				return "", errUnsafeDSNOverride
			}
			seenUser = true
			if username != "" {
				fields[i] = key + "=" + username
			}
		case strings.EqualFold(key, "PWD"):
			if seenPWD {
				return "", errUnsafeDSNOverride
			}
			seenPWD = true
			if password != "" {
				fields[i] = key + "=" + password
			}
		}
	}

	// Reuse an existing final delimiter (also handles an empty DSN).
	if (username != "" && !seenUser || password != "" && !seenPWD) && fields[len(fields)-1] == "" {
		fields = fields[:len(fields)-1]
	}
	if username != "" && !seenUser {
		fields = append(fields, "User="+username)
	}
	if password != "" && !seenPWD {
		fields = append(fields, "PWD="+password)
	}
	return strings.Join(fields, ";"), nil
}

func plainDSNKey(key string) bool {
	for _, c := range key {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return key != ""
}

func plainDSNValue(value string) bool {
	// The driver passes a C string to the SDK; there is no documented escape
	// convention here. It also selects its IPS connector by substring search.
	return utf8.ValidString(value) && !strings.ContainsAny(value, `;'"{}\`) &&
		strings.IndexFunc(value, unicode.IsControl) < 0 && !strings.Contains(strings.ToUpper(value), "IPS=")
}
