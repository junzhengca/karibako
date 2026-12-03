// Package gitformat identifies the object formats Karibako can transfer.
package gitformat

import (
	"crypto/sha1"
	"crypto/sha256"
	"regexp"
)

type Format string

const (
	SHA1   Format = "sha1"
	SHA256 Format = "sha256"
)

func (f Format) Size() int {
	switch f {
	case SHA1:
		return sha1.Size
	case SHA256:
		return sha256.Size
	default:
		return 0
	}
}

var hexOID = regexp.MustCompile(`^[0-9a-f]+$`)

func FromOID(oid string) Format {
	if !hexOID.MatchString(oid) {
		return ""
	}
	switch len(oid) {
	case sha1.Size * 2:
		return SHA1
	case sha256.Size * 2:
		return SHA256
	default:
		return ""
	}
}

func ValidOID(oid string) bool { return FromOID(oid) != "" }
