package monitors

import (
	"testing"

	"github.com/validaoxyz/hyperliquid-exporter/internal/config"
)

// --node-home must reach the replica monitor even when NODE_HOME says
// otherwise; the path was once derived before the flag was applied.
func TestReplicaMonitorFollowsNodeHomeFlag(t *testing.T) {
	t.Chdir(t.TempDir()) // keep godotenv away from a developer's .env
	t.Setenv("NODE_HOME", "/from-env")

	cfg := config.LoadConfig(&config.Flags{NodeHome: "/from-flag"})

	if got, want := NewReplicaMonitor(&cfg).dataDir, "/from-flag/data/replica_cmds"; got != want {
		t.Errorf("dataDir = %q, want %q", got, want)
	}
}
