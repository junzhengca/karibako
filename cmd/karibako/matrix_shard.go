//go:build ((linux || darwin) && (amd64 || arm64)) || (windows && amd64)

package main

import (
	"bufio"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"unicode/utf8"
)

type matrixShard struct {
	Shard int      `json:"shard,omitempty"`
	Cases []string `json:"cases,omitempty"`
}

func loadMatrixShards(path string, count int) ([]matrixShard, error) {
	if count == 0 {
		return []matrixShard{{}}, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	unique := map[string]struct{}{}
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		id := scanner.Text()
		if !utf8.ValidString(id) || strings.ContainsRune(id, 0) {
			return nil, fmt.Errorf("invalid test case identifier in %s", path)
		}
		if id != "" {
			unique[id] = struct{}{}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read cases from %s: %w", path, err)
	}
	if count > len(unique) {
		return nil, fmt.Errorf("cannot divide %d distinct cases among %d nonempty shards", len(unique), count)
	}
	shards := make([]matrixShard, count)
	for i := range shards {
		shards[i].Shard = i + 1
	}
	for i, id := range slices.Sorted(maps.Keys(unique)) {
		shard := &shards[i%count]
		shard.Cases = append(shard.Cases, id)
	}
	return shards, nil
}
