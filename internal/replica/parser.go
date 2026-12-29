package replica

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/validaoxyz/hyperliquid-exporter/internal/actiontypes"
)

// parser handles parsing of replica_cmds files
type Parser struct {
	bufferSize int
	blockPool  sync.Pool
}

// new replica parser
func NewParser(bufferSizeMB int) *Parser {
	p := &Parser{
		bufferSize: bufferSizeMB * 1024 * 1024,
	}
	p.blockPool = sync.Pool{
		New: func() any {
			return &ReplicaBlock{}
		},
	}
	return p
}

// get block from the pool and resets it
func (p *Parser) getBlock() *ReplicaBlock {
	block := p.blockPool.Get().(*ReplicaBlock)
	block.Reset()
	return block
}

// parses a replica_cmds file and returns block metrics
func (p *Parser) ParseFile(filePath string) ([]*BlockMetrics, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf("open file: %w", err)
	}
	defer func() { _ = file.Close() }()

	reader := bufio.NewReaderSize(file, p.bufferSize)
	return p.parseBlocks(reader)
}

// parses blocks from a reader
func (p *Parser) parseBlocks(reader io.Reader) ([]*BlockMetrics, error) {
	decoder := json.NewDecoder(reader)
	var blocks []*BlockMetrics

	for {
		// get block from pool
		block := p.getBlock()

		if err := decoder.Decode(block); err != nil {
			p.blockPool.Put(block) // Return to pool on error
			if err == io.EOF {
				break
			}
			return blocks, fmt.Errorf("decode block: %w", err)
		}

		metrics, err := p.ExtractMetrics(block)

		// return block to pool after extracting metrics
		p.blockPool.Put(block)

		if err != nil {
			// log error but continue processing
			continue
		}

		blocks = append(blocks, metrics)
	}

	return blocks, nil
}

// extracts metrics from a replica block
func (p *Parser) ExtractMetrics(block *ReplicaBlock) (*BlockMetrics, error) {
	start := time.Now()

	// parse time - try multiple formats
	var blockTime time.Time
	var err error

	// try RFC3339Nano first (with Z)
	blockTime, err = time.Parse(time.RFC3339Nano, block.ABCIBlock.Time)
	if err != nil {
		// try without timezone (assume UTC)
		blockTime, err = time.Parse("2006-01-02T15:04:05.999999999", block.ABCIBlock.Time)
		if err != nil {
			return nil, fmt.Errorf("parse time: %w", err)
		}
		// set to UTC since no timezone was specified
		blockTime = blockTime.UTC()
	}

	// count actions by type
	actionCounts := make(map[string]int)
	operationCounts := make(map[string]int)
	totalActions := 0
	totalOperations := 0
	malformed := 0

	// parse signed action bundles more efficiently
	if len(block.ABCIBlock.SignedActionBundles) > 0 {
		malformed, err = p.parseActionBundles(block.ABCIBlock.SignedActionBundles, actionCounts, operationCounts, &totalActions, &totalOperations)
		if err != nil {
			return nil, fmt.Errorf("parse action bundles: %w", err)
		}
	}

	// clear the raw JSON after parsing to free memory
	block.ABCIBlock.SignedActionBundles = nil

	// moved to parseActionBundles method

	return &BlockMetrics{
		Height:          0,
		Round:           block.ABCIBlock.Round,
		Time:            blockTime,
		Proposer:        block.ABCIBlock.Proposer,
		TotalActions:    totalActions,
		ActionCounts:    actionCounts,
		TotalOperations: totalOperations,
		OperationCounts: operationCounts,
		Malformed:       malformed,
		ProcessDuration: time.Since(start),
	}, nil
}

// parses action bundles more efficiently. malformed counts skipped bundles,
// actions without a readable type (counted as "other") and batched actions
// without a readable list (counted as one operation).
func (p *Parser) parseActionBundles(bundlesJSON json.RawMessage, actionCounts, operationCounts map[string]int, totalActions, totalOperations *int) (malformed int, err error) {
	// parse into array of arrays to match the actual structure: [[hash, bundle], ...]
	var bundles []json.RawMessage
	if err := json.Unmarshal(bundlesJSON, &bundles); err != nil {
		return 0, fmt.Errorf("unmarshal bundles: %w", err)
	}

	// process each bundle pair
	for _, bundlePair := range bundles {
		// each bundle is an array with 2 elements: [hash, bundleData]
		var pair []json.RawMessage
		if err := json.Unmarshal(bundlePair, &pair); err != nil {
			malformed++
			continue
		}

		if len(pair) < 2 {
			malformed++
			continue
		}

		// parse the second element which contains the bundle data
		var bundleData struct {
			SignedActions []signedAction `json:"signed_actions"`
		}

		// the error is ignored on purpose: the bytes are already valid JSON, so
		// it can only be a type mismatch, which leaves the offending value empty
		// and the rest decoded. One bad action must not cost its whole bundle.
		_ = json.Unmarshal(pair[1], &bundleData)
		if bundleData.SignedActions == nil {
			malformed++
			continue
		}

		// process signed actions
		for _, sa := range bundleData.SignedActions {
			action := sa.Action
			if action.Type == "" {
				action = sa.Compact
			}
			actionType, _ := actiontypes.Normalize(action.Type)
			operationCount, ok := countOperations(actionType, action)
			if action.Type == "" || !ok {
				malformed++
			}

			actionCounts[actionType]++
			*totalActions++
			operationCounts[actionType] += operationCount
			*totalOperations += operationCount
		}
	}

	return malformed, nil
}

// signedAction is one signed_actions entry, in either the full shape
// {"action":{...}} or the compact one {"a":{...},"A":{...}}. Auth is bound only
// because encoding/json matches keys case-insensitively: without it the A
// object would overwrite Compact.
type signedAction struct {
	Action  actionBody      `json:"action"`
	Compact actionBody      `json:"a"`
	Auth    json.RawMessage `json:"A"`
}

// actionBody holds the action fields the metrics need.
type actionBody struct {
	Type     string          `json:"type"`
	Orders   json.RawMessage `json:"orders"`
	Cancels  json.RawMessage `json:"cancels"`
	Modifies json.RawMessage `json:"modifies"`
}

// countOperations returns how many operations an action carries. ok is false
// when a batched action has no readable list; it then counts as one.
func countOperations(actionType string, action actionBody) (count int, ok bool) {
	var list json.RawMessage
	switch actionType {
	case ActionTypeOrder:
		list = action.Orders
	case ActionTypeCancel, ActionTypeCancelByCloid:
		list = action.Cancels
	case ActionTypeBatchModify:
		list = action.Modifies
	default:
		return 1, true
	}
	if n, ok := countJSONArrayElements(list); ok {
		return n, true
	}
	return 1, false
}

// counts elements in a JSON array. ok is false when data is absent or not
// an array, so callers can keep their default count.
func countJSONArrayElements(data json.RawMessage) (count int, ok bool) {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('[') {
		return 0, false
	}
	for dec.More() {
		var elem json.RawMessage
		if err := dec.Decode(&elem); err != nil {
			return count, true
		}
		count++
	}
	return count, true
}

// streams a replica_cmds file and calls the callback for each block
func (p *Parser) StreamFile(filePath string, callback func(*BlockMetrics) error) error {
	file, err := os.Open(filePath)
	if err != nil {
		return fmt.Errorf("open file: %w", err)
	}
	defer func() { _ = file.Close() }()

	reader := bufio.NewReaderSize(file, p.bufferSize)
	decoder := json.NewDecoder(reader)

	blockCount := 0
	for {
		// get block from pool
		block := p.getBlock()

		if err := decoder.Decode(block); err != nil {
			p.blockPool.Put(block) // return to pool on error
			if err == io.EOF {
				break
			}
			return fmt.Errorf("decode block: %w", err)
		}

		blockCount++

		metrics, err := p.ExtractMetrics(block)
		if err != nil {
			// return block to pool and continue
			p.blockPool.Put(block)
			// log error but continue processing
			continue
		}

		// return block to pool after extracting metrics
		p.blockPool.Put(block)

		if err := callback(metrics); err != nil {
			return fmt.Errorf("callback error: %w", err)
		}
	}

	return nil
}

// parses a single line into a ReplicaBlock using the pool
func (p *Parser) ParseBlockFromLine(line []byte) (*ReplicaBlock, error) {
	block := p.getBlock()
	if err := json.Unmarshal(line, block); err != nil {
		p.blockPool.Put(block) // return to pool on error
		return nil, err
	}
	return block, nil
}

// returns a block to the pool after clearing it
func (p *Parser) ReturnBlock(block *ReplicaBlock) {
	block.Reset()
	p.blockPool.Put(block)
}
