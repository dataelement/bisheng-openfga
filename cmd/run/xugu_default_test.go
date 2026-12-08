//go:build !linux || !cgo || !xugu || (!amd64 && !arm64)

package run

import (
	"testing"

	"github.com/stretchr/testify/require"

	serverconfig "github.com/openfga/openfga/pkg/server/config"
	"github.com/openfga/openfga/pkg/storage/xugu"
)

func TestXuguRunRequiresDriver(t *testing.T) {
	cfg := serverconfig.DefaultConfig()
	cfg.Datastore.Engine = "xugu"
	var server ServerContext
	_, _, err := server.datastoreConfig(cfg)
	require.ErrorIs(t, err, xugu.ErrDriverNotRegistered)
}
