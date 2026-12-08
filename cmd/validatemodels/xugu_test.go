package validatemodels

import (
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
)

func TestXuguValidateCredentialFlags(t *testing.T) {
	t.Cleanup(viper.Reset)
	t.Setenv("OPENFGA_DATASTORE_USERNAME", "")
	t.Setenv("OPENFGA_DATASTORE_PASSWORD", "")
	for _, tc := range []struct{ username, password string }{{}, {"fixture-user", ""}, {"", "fixture-password"}, {"fixture-user", "fixture-password"}} {
		cmd := NewValidateCommand()
		args := []string{"--datastore-engine=xugu"}
		if tc.username != "" {
			args = append(args, "--datastore-username="+tc.username)
		}
		if tc.password != "" {
			args = append(args, "--datastore-password="+tc.password)
		}
		require.NoError(t, cmd.ParseFlags(args))
		cmd.PreRun(cmd, nil)
		require.Equal(t, tc.username, viper.GetString("datastore.username"))
		require.Equal(t, tc.password, viper.GetString("datastore.password"))
	}
}
