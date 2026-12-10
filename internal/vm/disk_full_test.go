//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"encoding/json"
	"testing"
)

func TestDiskFullEvent(t *testing.T) {
	for event, want := range map[string]bool{
		`{"event":"BLOCK_IO_ERROR","data":{"device":"virtio0","operation":"write","action":"stop","nospace":true,"reason":"No space left on device"}}`: true,
		`{"event":"BLOCK_IO_ERROR","data":{"device":"virtio0","operation":"read","action":"report","reason":"Input/output error"}}`:                    false,
		`{"event":"STOP"}`: false,
		`{"return":{}}`:    false,
	} {
		var msg map[string]json.RawMessage
		if err := json.Unmarshal([]byte(event), &msg); err != nil {
			t.Fatal(err)
		}
		if diskFullEvent(msg) != want {
			t.Errorf("diskFullEvent(%s) = %t", event, !want)
		}
	}
}
