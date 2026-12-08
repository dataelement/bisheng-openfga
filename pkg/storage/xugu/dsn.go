package xugu

import (
	"errors"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"
)

var errUnsafeDSNOverride = errors.New("cannot safely override Xugu DSN credentials")

// LockTimeoutEnv names the opt-in setting for the server-side lock wait limit.
// It is empty by default: the parameter is not documented by the SDK vendor and
// its unit and scope must be confirmed against a real server before enabling.
const LockTimeoutEnv = "OPENFGA_XUGU_LOCK_TIMEOUT"

// LockTimeoutFromEnv returns the configured raw lock timeout value, or "" when
// the setting is absent.
func LockTimeoutFromEnv() string {
	return strings.TrimSpace(os.Getenv(LockTimeoutEnv))
}

// ApplyLockTimeout adds LOCK_TIMEOUT to a semicolon-separated Xugu DSN. An empty
// value leaves the DSN untouched. The value is passed through unmodified because
// the vendor does not document the unit; the accompanying probe test is what
// establishes whether a given value is honoured.
//
// LOCK_TIMEOUT only bounds waits for row locks inside the server. It does not
// bound connection handshakes or a stalled network read, and it is therefore not
// a substitute for the cancellation primitive the SDK is missing.
func ApplyLockTimeout(dsn, value string) (string, error) {
	if value == "" {
		return dsn, nil
	}
	if !plainDSNValue(value) {
		return "", errUnsafeDSNOverride
	}
	fields := strings.Split(dsn, ";")
	for i, field := range fields {
		if field == "" {
			continue
		}
		key, existing, ok := strings.Cut(field, "=")
		if !ok || !plainDSNKey(key) || !plainDSNValue(existing) {
			return "", errUnsafeDSNOverride
		}
		if strings.EqualFold(key, "LOCK_TIMEOUT") {
			// Overwrite in place so the caller's explicit setting wins and the
			// server never sees a duplicate key.
			fields[i] = key + "=" + value
			return strings.Join(fields, ";"), nil
		}
	}
	if fields[len(fields)-1] == "" {
		fields = fields[:len(fields)-1]
	}
	fields = append(fields, "LOCK_TIMEOUT="+value)
	return strings.Join(fields, ";"), nil
}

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
