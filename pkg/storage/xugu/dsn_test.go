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
