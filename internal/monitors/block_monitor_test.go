package monitors

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/validaoxyz/hyperliquid-exporter/internal/cache"
	"github.com/validaoxyz/hyperliquid-exporter/internal/config"
)

func initBlockGlobals(t *testing.T) {
	t.Helper()
	initTestMetrics(t)
	lastBlockTimes = cache.NewLRUCache(10, 0)
	blockHeightsByState = cache.NewLRUCache(10, 0)
	t.Cleanup(func() {
		lastBlockTimes = cache.NewLRUCache(10, 0)
		blockHeightsByState = cache.NewLRUCache(10, 0)
	})
}

func TestParseBlockTimeLine(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name      string
		line      string
		stateType string
		wantErr   bool
	}{
		{
			name:      "valid fast block",
			line:      `{"height":1000,"block_time":"2025-01-01T00:00:01.000000000","apply_duration":0.005,"begin_block_wall_time":"2025-01-01T00:00:00.995"}`,
			stateType: "fast",
			wantErr:   false,
		},
		{
			name:      "valid slow block",
			line:      `{"height":999,"block_time":"2025-01-01T00:00:00.500000000","apply_duration":0.010}`,
			stateType: "slow",
			wantErr:   false,
		},
		{
			name:      "missing height",
			line:      `{"block_time":"2025-01-01T00:00:01.000","apply_duration":0.005}`,
			stateType: "fast",
			wantErr:   true,
		},
		{
			name:      "missing block_time",
			line:      `{"height":1000,"apply_duration":0.005}`,
			stateType: "fast",
			wantErr:   true,
		},
		{
			name:      "missing apply_duration",
			line:      `{"height":1000,"block_time":"2025-01-01T00:00:01.000"}`,
			stateType: "fast",
			wantErr:   true,
		},
		{
			name:      "malformed JSON",
			line:      `{broken`,
			stateType: "fast",
			wantErr:   true,
		},
		{
			name:      "empty string",
			line:      ``,
			stateType: "fast",
			wantErr:   true,
		},
		{
			name:      "invalid block_time format",
			line:      `{"height":1000,"block_time":"not-a-time","apply_duration":0.005}`,
			stateType: "fast",
			wantErr:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			initBlockGlobals(t)
			err := parseBlockTimeLine(ctx, tt.line, tt.stateType)
			if (err != nil) != tt.wantErr {
				t.Errorf("parseBlockTimeLine() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestParseBlockTimeLine_BlockTimeDiff(t *testing.T) {
	ctx := context.Background()
	initBlockGlobals(t)

	// first block sets the baseline
	line1 := `{"height":100,"block_time":"2025-01-01T00:00:00.000000000","apply_duration":0.001}`
	if err := parseBlockTimeLine(ctx, line1, "fast"); err != nil {
		t.Fatalf("first block: %v", err)
	}

	// second block should compute a diff without error
	line2 := `{"height":101,"block_time":"2025-01-01T00:00:01.000000000","apply_duration":0.001}`
	if err := parseBlockTimeLine(ctx, line2, "fast"); err != nil {
		t.Fatalf("second block: %v", err)
	}

	// verify block heights are tracked
	heightsIface, exists := blockHeightsByState.Get("fast")
	if !exists {
		t.Fatal("block heights not stored")
	}
	heights := heightsIface.([]int64)
	if len(heights) != 2 {
		t.Errorf("expected 2 heights, got %d", len(heights))
	}
}

func TestParseBlockTimeLine_Propagation(t *testing.T) {
	ctx := context.Background()
	initBlockGlobals(t)

	type sample struct {
		ms     float64
		state  string
		parent string
	}
	var got []sample
	orig := recordPropagationLatency
	recordPropagationLatency = func(ms float64, state, parent string) {
		got = append(got, sample{ms, state, parent})
	}
	origQ := quality
	quality = newParentQuality()
	t.Cleanup(func() {
		recordPropagationLatency = orig
		quality = origQ
	})

	// no parent known yet: attributed to "unknown"
	line := `{"height":1,"block_time":"2025-01-01T00:00:00.000000000","apply_duration":0.001,"begin_block_wall_time":"2025-01-01T00:00:00.150500000"}`
	if err := parseBlockTimeLine(ctx, line, "fast"); err != nil {
		t.Fatal(err)
	}
	quality.SetParent("10.0.0.1")
	line = `{"height":2,"block_time":"2025-01-01T00:00:01.000000000","apply_duration":0.001,"begin_block_wall_time":"2025-01-01T00:00:01.200000000"}`
	if err := parseBlockTimeLine(ctx, line, "fast"); err != nil {
		t.Fatal(err)
	}
	// negative delta (clock skew) and missing field both produce no sample
	line = `{"height":3,"block_time":"2025-01-01T00:00:02.000000000","apply_duration":0.001,"begin_block_wall_time":"2025-01-01T00:00:01.900000000"}`
	if err := parseBlockTimeLine(ctx, line, "fast"); err != nil {
		t.Fatal(err)
	}
	line = `{"height":4,"block_time":"2025-01-01T00:00:03.000000000","apply_duration":0.001}`
	if err := parseBlockTimeLine(ctx, line, "slow"); err != nil {
		t.Fatal(err)
	}

	want := []sample{{150.5, "fast", unknownParent}, {200, "fast", "10.0.0.1"}}
	if len(got) != len(want) {
		t.Fatalf("got %d samples %v, want %v", len(got), got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("sample %d = %v, want %v", i, got[i], want[i])
		}
	}
}

func TestParseLegacyBlockTimeLine(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name    string
		line    string
		wantErr bool
	}{
		{
			name:    "valid legacy line",
			line:    `{"height":500,"block_time":"2025-01-01T00:00:00.000000000","apply_duration":0.003}`,
			wantErr: false,
		},
		{
			name:    "malformed JSON",
			line:    `{broken`,
			wantErr: true,
		},
		{
			name:    "missing required fields",
			line:    `{"height":500}`,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			initBlockGlobals(t)
			err := parseLegacyBlockTimeLine(ctx, tt.line)
			if (err != nil) != tt.wantErr {
				t.Errorf("parseLegacyBlockTimeLine() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

// On a new node the exporter can start before hl-node has created its block
// time directories.
func TestStartBlockMonitor_DirectoriesAppearLater(t *testing.T) {
	initBlockGlobals(t)
	home := t.TempDir()

	synctest.Test(t, func(t *testing.T) {
		StartBlockMonitor(t.Context(), config.Config{NodeHome: home}, nil)
		synctest.Wait()

		files := map[string]string{}
		for state, dir := range map[string]string{"fast": "node_fast_block_times", "slow": "node_slow_block_times"} {
			hourly := filepath.Join(home, "data", dir, "hourly", "20250101")
			if err := os.MkdirAll(hourly, 0o755); err != nil {
				t.Fatal(err)
			}
			files[state] = filepath.Join(hourly, "0")
			appendFile(t, files[state], `{"height":100,"block_time":"2025-01-01T00:00:00.000000000","apply_duration":0.001}`+"\n")
		}

		// long enough for the tailers to find the files and seek to their end
		time.Sleep(time.Minute)
		for _, file := range files {
			appendFile(t, file, `{"height":101,"block_time":"2025-01-01T00:00:01.000000000","apply_duration":0.001}`+"\n")
		}
		time.Sleep(time.Second)
		synctest.Wait()

		for state := range files {
			heights, ok := blockHeightsByState.Get(state)
			if !ok {
				t.Errorf("no %s blocks read", state)
				continue
			}
			if got := heights.([]int64); len(got) != 1 || got[0] != 101 {
				t.Errorf("%s heights = %v, want [101]", state, got)
			}
		}
	})
}
