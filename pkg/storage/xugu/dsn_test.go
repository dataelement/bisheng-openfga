package xugu

import "testing"

func TestOverrideDSNCredentials(t *testing.T) {
	const base = "IP=example.invalid;uSeR=fixture-A;pWd=fixture-B;SCHEMA=demo;;EXTRA=a=b;"
	for _, tc := range []struct{ name, dsn, user, pwd, want string }{
		{"neither", base, "", "", base},
		{"opaque passthrough", `DB={opaque;unparsed};`, "", "", `DB={opaque;unparsed};`},
		{"username only", base, "测试@x", "", "IP=example.invalid;uSeR=测试@x;pWd=fixture-B;SCHEMA=demo;;EXTRA=a=b;"},
		{"password only", base, "", "x=+%40/@!:#?", "IP=example.invalid;uSeR=fixture-A;pWd=x=+%40/@!:#?;SCHEMA=demo;;EXTRA=a=b;"},
		{"both", "PWD=;USER=", "A", "B", "PWD=B;USER=A"},
		{"append missing", "DB=demo", "A", "B", "DB=demo;User=A;PWD=B"},
		{"reuse trailing delimiter", "DB=demo;", "", "B", "DB=demo;PWD=B"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := OverrideDSNCredentials(tc.dsn, tc.user, tc.pwd)
			if err != nil || got != tc.want {
				t.Fatal("unexpected DSN rewrite result")
			}
		})
	}
}

func TestOverrideDSNCredentialsRejectsAmbiguity(t *testing.T) {
	for _, tc := range []struct{ name, dsn, user, pwd string }{
		{"duplicate", "User=A;Pwd=B;uSER=C", "D", ""},
		{"duplicate password", "PWD=A;pWd=B", "", "C"},
		{"malformed segment", "PWD=A;fragment", "B", ""},
		{"empty key", "=A;User=B", "C", ""},
		{"ambiguous key", "User =A", "B", ""},
		{"quoted separator", `DB="A;User=B"`, "C", ""},
		{"braced separator", `PWD={A;DB=B}`, "C", ""},
		{"escaped separator", `PWD=A\;User=B`, "C", ""},
		{"nul in input", "DB=A\x00;User=B", "C", ""},
		{"newline in override", "DB=A", "B\nC", ""},
		{"parameter injection", "DB=A", "", "B;User=C"},
		{"unsupported quote", "DB=A", "B'C", ""},
		{"ambiguous whitespace", "DB=A", "", " B "},
		{"connector route marker", "DB=A", "", "xIps=y"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := OverrideDSNCredentials(tc.dsn, tc.user, tc.pwd)
			if got != "" || err == nil || err.Error() != "cannot safely override Xugu DSN credentials" {
				t.Fatal("expected an empty result and a redacted error")
			}
		})
	}
}

func TestApplyLockTimeout(t *testing.T) {
	for _, tc := range []struct{ name, dsn, value, want string }{
		{"disabled", "IP=example.invalid;DB=demo", "", "IP=example.invalid;DB=demo"},
		{"append", "IP=example.invalid;DB=demo", "30", "IP=example.invalid;DB=demo;LOCK_TIMEOUT=30"},
		{"reuse trailing delimiter", "IP=example.invalid;", "30", "IP=example.invalid;LOCK_TIMEOUT=30"},
		{"overwrite existing key in place", "IP=a;lock_timeout=5;DB=b", "30", "IP=a;lock_timeout=30;DB=b"},
		{"only key", "LOCK_TIMEOUT=5", "30", "LOCK_TIMEOUT=30"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ApplyLockTimeout(tc.dsn, tc.value)
			if err != nil || got != tc.want {
				t.Fatalf("ApplyLockTimeout(%q,%q) = (%q,%v)", tc.dsn, tc.value, got, err)
			}
		})
	}
}

// The value reaches the server verbatim, so it is held to the same escaping
// rules as credentials: nothing that could inject another DSN field.
func TestApplyLockTimeoutRejectsUnsafeValues(t *testing.T) {
	for _, tc := range []struct{ name, dsn, value string }{
		{"field injection", "DB=demo", "30;User=admin"},
		{"quote", "DB=demo", `30"`},
		{"brace", "DB=demo", "30}"},
		{"nul byte", "DB=demo", "30\x00"},
		{"control char", "DB=demo", "30\n"},
		{"connector route", "DB=demo", "IPS=1"},
		{"opaque dsn", `DB={opaque;unparsed}`, "30"},
		{"duplicate unparsable segment", "DB=demo;fragment", "30"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ApplyLockTimeout(tc.dsn, tc.value)
			if got != "" || err == nil {
				t.Fatalf("expected rejection, got (%q,%v)", got, err)
			}
		})
	}
}

// An empty setting must never perturb a caller's DSN, including opaque syntax
// the driver may accept.
func TestApplyLockTimeoutDisabledPassesThrough(t *testing.T) {
	const opaque = `DB={opaque;unparsed};User=a;PWD=b`
	got, err := ApplyLockTimeout(opaque, "")
	if err != nil || got != opaque {
		t.Fatalf("disabled setting changed the DSN: %q %v", got, err)
	}
}
