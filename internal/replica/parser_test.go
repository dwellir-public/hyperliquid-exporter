package replica

import (
	"encoding/json"
	"maps"
	"testing"
	"time"
)

// --- countJSONArrayElements ---

func TestCountEmpty(t *testing.T) {
	if got, _ := countJSONArrayElements(json.RawMessage(`[]`)); got != 0 {
		t.Fatalf("got %d, want 0", got)
	}
	if got, _ := countJSONArrayElements(json.RawMessage(` [ ] `)); got != 0 {
		t.Fatalf("got %d, want 0 for whitespace-only array", got)
	}
}

func TestCountSingle(t *testing.T) {
	if got, _ := countJSONArrayElements(json.RawMessage(`[{"id":1}]`)); got != 1 {
		t.Fatalf("got %d, want 1", got)
	}
}

func TestCountMultiple(t *testing.T) {
	if got, _ := countJSONArrayElements(json.RawMessage(`[1,2,3]`)); got != 3 {
		t.Fatalf("got %d, want 3", got)
	}
}

func TestCountNested(t *testing.T) {
	// nested commas at depth>1 should not be counted
	if got, _ := countJSONArrayElements(json.RawMessage(`[1,[2,3],4]`)); got != 3 {
		t.Fatalf("got %d, want 3", got)
	}
}

func TestCountEscapedComma(t *testing.T) {
	if got, _ := countJSONArrayElements(json.RawMessage(`["a,b","c"]`)); got != 2 {
		t.Fatalf("got %d, want 2", got)
	}
}

func TestCountEscapedQuote(t *testing.T) {
	if got, _ := countJSONArrayElements(json.RawMessage(`["a\"b","c"]`)); got != 2 {
		t.Fatalf("got %d, want 2", got)
	}
}

func TestCountNestedObjects(t *testing.T) {
	// commas inside objects must not count as elements
	data := `[{"a":1,"b":2},{"c":3}]`
	if got, _ := countJSONArrayElements(json.RawMessage(data)); got != 2 {
		t.Fatalf("got %d, want 2", got)
	}
}

func TestCountSingleOrder(t *testing.T) {
	// one order with six fields is one operation
	data := `[{"a":0,"b":true,"p":"100.5","s":"1.0","r":false,"t":{"limit":{"tif":"Gtc"}}}]`
	if got, _ := countJSONArrayElements(json.RawMessage(data)); got != 1 {
		t.Fatalf("got %d, want 1", got)
	}
}

func TestCountNotArray(t *testing.T) {
	for _, in := range []string{`{"a":1}`, `null`, ``} {
		if _, ok := countJSONArrayElements(json.RawMessage(in)); ok {
			t.Errorf("%q: ok = true, want false", in)
		}
	}
	if got, ok := countJSONArrayElements(json.RawMessage(`[1,2`)); got != 2 || !ok {
		t.Fatalf("got %d,%v, want 2,true for truncated array", got, ok)
	}
}

// --- ExtractMetrics ---

func TestExtractBasic(t *testing.T) {
	p := NewParser(1)
	block := &ReplicaBlock{}
	block.ABCIBlock.Time = "2024-06-15T12:30:00.123456789Z"
	block.ABCIBlock.Round = 42
	block.ABCIBlock.Proposer = "0xabc"

	m, err := p.ExtractMetrics(block)
	if err != nil {
		t.Fatal(err)
	}
	if m.Round != 42 {
		t.Errorf("Round = %d, want 42", m.Round)
	}
	if m.Proposer != "0xabc" {
		t.Errorf("Proposer = %q, want 0xabc", m.Proposer)
	}
	if m.TotalActions != 0 {
		t.Errorf("TotalActions = %d, want 0", m.TotalActions)
	}
	if m.TotalOperations != 0 {
		t.Errorf("TotalOperations = %d, want 0", m.TotalOperations)
	}
}

func TestExtractTimeRFC3339(t *testing.T) {
	p := NewParser(1)
	block := &ReplicaBlock{}
	block.ABCIBlock.Time = "2024-01-01T00:00:00.123Z"

	m, err := p.ExtractMetrics(block)
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2024, 1, 1, 0, 0, 0, 123000000, time.UTC)
	if !m.Time.Equal(want) {
		t.Errorf("Time = %v, want %v", m.Time, want)
	}
}

func TestExtractTimeFallback(t *testing.T) {
	p := NewParser(1)
	block := &ReplicaBlock{}
	block.ABCIBlock.Time = "2024-01-01T00:00:00.123"

	m, err := p.ExtractMetrics(block)
	if err != nil {
		t.Fatal(err)
	}
	if m.Time.Location() != time.UTC {
		t.Errorf("expected UTC, got %v", m.Time.Location())
	}
}

func TestExtractTimeBad(t *testing.T) {
	p := NewParser(1)
	block := &ReplicaBlock{}
	block.ABCIBlock.Time = "not-a-time"

	_, err := p.ExtractMetrics(block)
	if err == nil {
		t.Fatal("expected error for bad time")
	}
}

func TestExtractWithActions(t *testing.T) {
	p := NewParser(1)
	block := &ReplicaBlock{}
	block.ABCIBlock.Time = "2024-01-01T00:00:00Z"

	// structure: [[hash, bundleData], ...]
	bundles := `[
		["hash1", {
			"signed_actions": [
				{"action": {"type": "order", "orders": [{"o":1},{"o":2}]}},
				{"action": {"type": "cancel", "cancels": [{"c":1}]}},
				{"action": {"type": "evmRawTx"}}
			]
		}]
	]`
	block.ABCIBlock.SignedActionBundles = json.RawMessage(bundles)

	m, err := p.ExtractMetrics(block)
	if err != nil {
		t.Fatal(err)
	}
	if m.TotalActions != 3 {
		t.Errorf("TotalActions = %d, want 3", m.TotalActions)
	}
	if m.ActionCounts[ActionTypeOrder] != 1 {
		t.Errorf("order actions = %d, want 1", m.ActionCounts[ActionTypeOrder])
	}
	if m.OperationCounts[ActionTypeOrder] != 2 {
		t.Errorf("order operations = %d, want 2", m.OperationCounts[ActionTypeOrder])
	}
	if m.OperationCounts[ActionTypeCancel] != 1 {
		t.Errorf("cancel operations = %d, want 1", m.OperationCounts[ActionTypeCancel])
	}
	if m.OperationCounts[ActionTypeEvmRawTx] != 1 {
		t.Errorf("evmRawTx operations = %d, want 1", m.OperationCounts[ActionTypeEvmRawTx])
	}
}

// --- parseActionBundles ---

func TestBundleOperationCounting(t *testing.T) {
	p := NewParser(1)
	bundles := json.RawMessage(`[
		["hash", {
			"signed_actions": [
				{"action": {"type": "order", "orders": [{"o":1},{"o":2},{"o":3}]}}
			]
		}]
	]`)

	actionCounts := make(map[string]int)
	operationCounts := make(map[string]int)
	var totalActions, totalOps int

	if _, err := p.parseActionBundles(bundles, actionCounts, operationCounts, &totalActions, &totalOps); err != nil {
		t.Fatal(err)
	}
	if actionCounts[ActionTypeOrder] != 1 {
		t.Errorf("action count = %d, want 1", actionCounts[ActionTypeOrder])
	}
	if operationCounts[ActionTypeOrder] != 3 {
		t.Errorf("operation count = %d, want 3", operationCounts[ActionTypeOrder])
	}
}

func TestBundleEmptyType(t *testing.T) {
	p := NewParser(1)
	bundles := json.RawMessage(`[
		["hash", {
			"signed_actions": [
				{"action": {"type": ""}}
			]
		}]
	]`)

	actionCounts := make(map[string]int)
	operationCounts := make(map[string]int)
	var totalActions, totalOps int

	if _, err := p.parseActionBundles(bundles, actionCounts, operationCounts, &totalActions, &totalOps); err != nil {
		t.Fatal(err)
	}
	if actionCounts[ActionTypeOther] != 1 {
		t.Errorf("expected empty type counted as 'other', got %v", actionCounts)
	}
}

func TestBundleMalformedSkipped(t *testing.T) {
	p := NewParser(1)
	// only the last pair is readable
	bundles := json.RawMessage(`[
		"not-an-array",
		["short"],
		["hash1", 7],
		["hash1", {"signed_actions": 7}],
		["hash1", {"signed_actions": null}],
		["hash1", {"renamed": [{"action": {"type": "noop"}}]}],
		["empty", {"signed_actions": []}],
		["hash2", {
			"signed_actions": [
				{"action": {"type": "order", "orders": [{"o":1}]}}
			]
		}]
	]`)

	actionCounts := make(map[string]int)
	operationCounts := make(map[string]int)
	var totalActions, totalOps int

	malformed, err := p.parseActionBundles(bundles, actionCounts, operationCounts, &totalActions, &totalOps)
	if err != nil {
		t.Fatal(err)
	}
	if malformed != 6 {
		t.Errorf("malformed = %d, want 6", malformed)
	}
	if totalActions != 1 {
		t.Errorf("totalActions = %d, want 1 (malformed should be skipped)", totalActions)
	}
}

// --- ParseBlockFromLine ---

func TestParseValidLine(t *testing.T) {
	p := NewParser(1)
	line := []byte(`{"abci_block":{"time":"2024-01-01T00:00:00Z","round":5,"proposer":"0xabc"}}`)

	block, err := p.ParseBlockFromLine(line)
	if err != nil {
		t.Fatal(err)
	}
	defer p.ReturnBlock(block)

	if block.ABCIBlock.Round != 5 {
		t.Errorf("Round = %d, want 5", block.ABCIBlock.Round)
	}
	if block.ABCIBlock.Proposer != "0xabc" {
		t.Errorf("Proposer = %q, want 0xabc", block.ABCIBlock.Proposer)
	}
}

func TestParseInvalidLine(t *testing.T) {
	p := NewParser(1)
	_, err := p.ParseBlockFromLine([]byte(`{invalid`))
	if err == nil {
		t.Fatal("expected error for invalid JSON")
	}
}

// --- Reset ---

func TestResetClearsFields(t *testing.T) {
	block := &ReplicaBlock{}
	block.ABCIBlock.Time = "some-time"
	block.ABCIBlock.Round = 99
	block.ABCIBlock.Proposer = "0xabc"
	block.ABCIBlock.SignedActionBundles = json.RawMessage(`[1,2,3]`)

	block.Reset()

	if block.ABCIBlock.Time != "" {
		t.Errorf("Time not cleared: %q", block.ABCIBlock.Time)
	}
	if block.ABCIBlock.Round != 0 {
		t.Errorf("Round not cleared: %d", block.ABCIBlock.Round)
	}
	if block.ABCIBlock.Proposer != "" {
		t.Errorf("Proposer not cleared: %q", block.ABCIBlock.Proposer)
	}
	if block.ABCIBlock.SignedActionBundles != nil {
		t.Error("SignedActionBundles not cleared")
	}
}

func TestBundleNewActionTypes(t *testing.T) {
	p := NewParser(1)
	// upstream fixture testnet_new_action_types.constructed.jsonl (v4.0.7)
	bundles := json.RawMessage(`[
		["hash", {"signed_actions":[{"action":{"type":"outcomeDeploy"}},{"action":{"type":"trailingStop"}},{"action":{"type":"notARealAction"}}]}]
	]`)

	actionCounts := make(map[string]int)
	operationCounts := make(map[string]int)
	var totalActions, totalOps int
	if _, err := p.parseActionBundles(bundles, actionCounts, operationCounts, &totalActions, &totalOps); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"outcomeDeploy", "trailingStop", ActionTypeOther} {
		if actionCounts[want] != 1 {
			t.Errorf("actionCounts[%s] = %d, want 1 (all: %v)", want, actionCounts[want], actionCounts)
		}
	}
}

// hl-node writes signed actions in the full {"action":...} shape or the
// compact {"a":...,"A":...} one, and both can sit in the same bundle.
func TestExtractSignedActionShapes(t *testing.T) {
	for name, tc := range map[string]struct {
		actions   string
		counts    map[string]int
		ops       map[string]int
		malformed int
	}{
		"full": {
			actions: `{"action":{"type":"order","orders":[{},{}]},"nonce":1}`,
			counts:  map[string]int{"order": 1},
			ops:     map[string]int{"order": 2},
		},
		"compact": {
			actions: `{"a":{"type":"order","orders":[{},{}]},"k":"k","u":"u","n":1,"e":null,"l":null,"A":{"1":{}}},
				{"a":{"type":"batchModify","modifies":[{},{},{}]},"A":{}}`,
			counts: map[string]int{"order": 1, "batchModify": 1},
			ops:    map[string]int{"order": 2, "batchModify": 3},
		},
		"auth never read as the action": {
			actions: `{"A":{"type":"cancel"},"a":{"type":"noop"}},{"a":{"type":"noop"},"A":{"type":"cancel"}}`,
			counts:  map[string]int{"noop": 2},
			ops:     map[string]int{"noop": 2},
		},
		"mixed": {
			actions: `{"action":{"type":"noop"}},{"a":{"type":"setAuthState","slh":null},"A":{"1":{}}}`,
			counts:  map[string]int{"noop": 1, "setAuthState": 1},
			ops:     map[string]int{"noop": 1, "setAuthState": 1},
		},
		"unknown type is not malformed": {
			actions: `{"a":{"type":"futureAction"},"A":{}}`,
			counts:  map[string]int{"other": 1},
			ops:     map[string]int{"other": 1},
		},
		"unreadable operation list counts as one": {
			actions:   `{"a":{"type":"batchModify","modifies":false},"A":{}},{"a":{"type":"order","o":[{},{}]},"A":{}},{"a":{"type":"twapOrder","twap":{}},"A":{}}`,
			counts:    map[string]int{"batchModify": 1, "order": 1, "twapOrder": 1},
			ops:       map[string]int{"batchModify": 1, "order": 1, "twapOrder": 1},
			malformed: 2,
		},
		"unreadable actions keep the rest of the bundle": {
			actions:   `{"action":{"type":"noop"}},{"action":42},{"a":{"type":7},"A":{}},{"A":{"type":"noop"}},{"x":{"type":"noop"}},9`,
			counts:    map[string]int{"noop": 1, "other": 5},
			ops:       map[string]int{"noop": 1, "other": 5},
			malformed: 5,
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := NewParser(1)
			block, err := p.ParseBlockFromLine([]byte(`{"abci_block":{"time":"2026-12-20T22:00:00","round":101,"proposer":"0xabc","signed_action_bundles":[["hash",{"signed_actions":[` + tc.actions + `]}]]}}`))
			if err != nil {
				t.Fatal(err)
			}
			defer p.ReturnBlock(block)
			m, err := p.ExtractMetrics(block)
			if err != nil {
				t.Fatal(err)
			}
			if !maps.Equal(m.ActionCounts, tc.counts) {
				t.Errorf("ActionCounts = %v, want %v", m.ActionCounts, tc.counts)
			}
			if !maps.Equal(m.OperationCounts, tc.ops) {
				t.Errorf("OperationCounts = %v, want %v", m.OperationCounts, tc.ops)
			}
			if m.Malformed != tc.malformed {
				t.Errorf("Malformed = %d, want %d", m.Malformed, tc.malformed)
			}
		})
	}
}
