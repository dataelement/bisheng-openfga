//go:build !linux || !cgo || !xugu || (!amd64 && !arm64)

package validatemodels

import (
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"

	"github.com/openfga/openfga/pkg/storage/xugu"
)

func TestXuguValidateRequiresDriver(t *testing.T) {
	t.Cleanup(viper.Reset)
	cmd := NewValidateCommand()
	cmd.SetArgs([]string{"--datastore-engine=xugu"})
	require.ErrorIs(t, cmd.Execute(), xugu.ErrDriverNotRegistered)
}
