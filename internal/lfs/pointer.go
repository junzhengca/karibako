// Package lfs implements the standard Git LFS pointer and object layout.
package lfs

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

const MaxPointer = 1024

var oidPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

type Pointer struct {
	OID  string
	Size int64
}

func (p Pointer) String() string {
	return fmt.Sprintf("version https://git-lfs.github.com/spec/v1\noid sha256:%s\nsize %d\n", p.OID, p.Size)
}

func Parse(data []byte) (Pointer, bool) {
	var p Pointer
	lines := strings.Split(string(data), "\n")
	if len(lines) != 4 {
		return p, false
	}
	p.OID = strings.TrimPrefix(lines[1], "oid sha256:")
	size, err := strconv.ParseInt(strings.TrimPrefix(lines[2], "size "), 10, 64)
	if err != nil || size < 0 || !oidPattern.MatchString(p.OID) {
		return Pointer{}, false
	}
	p.Size = size
	return p, p.String() == string(data)
}

func (p Pointer) ObjectPath() string {
	return p.OID[:2] + "/" + p.OID[2:4] + "/" + p.OID
}
