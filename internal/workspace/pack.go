package workspace

import (
	"bufio"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"io"

	"github.com/junzhengca/karibako/internal/gitformat"
)

// Git limits compressed input to index-pack, but compact packs can expand far
// beyond that limit. Check inflated sizes and delta target sizes before
// handing untrusted bytes to the host's Git implementation.
func checkPack(r io.Reader, format gitformat.Format) error {
	return checkPackWithin(r, format, maxExpanded)
}

func checkPackWithin(r io.Reader, format gitformat.Format, limit uint64) error {
	hashBytes := int64(format.Size())
	if hashBytes == 0 {
		return errors.New("unsupported Git pack object format")
	}
	br := bufio.NewReader(r)
	var header [12]byte
	if _, err := io.ReadFull(br, header[:]); err != nil {
		return err
	}
	version := binary.BigEndian.Uint32(header[4:8])
	count := binary.BigEndian.Uint32(header[8:])
	if string(header[:4]) != "PACK" || (version != 2 && version != 3) || count > 100000 {
		return errors.New("invalid or oversized Git pack")
	}
	var inflated, resolved uint64
	for range count {
		b, err := br.ReadByte()
		if err != nil {
			return err
		}
		kind := b >> 4 & 7
		size := uint64(b & 15)
		for shift := 4; b&128 != 0; shift += 7 {
			if shift >= 32 {
				return errors.New("oversized pack object")
			}
			b, err = br.ReadByte()
			if err != nil {
				return err
			}
			size |= uint64(b&127) << shift
		}
		switch kind {
		case 1, 2, 3, 4:
		case 6:
			for i := 0; ; i++ {
				if i >= 10 {
					return errors.New("invalid pack delta offset")
				}
				b, err = br.ReadByte()
				if err != nil {
					return err
				}
				if b&128 == 0 {
					break
				}
			}
		case 7:
			if _, err := io.CopyN(io.Discard, br, hashBytes); err != nil {
				return err
			}
		default:
			return errors.New("invalid Git object type")
		}
		if size > limit-inflated {
			return errors.New("Git pack expands beyond quota")
		}
		inflated += size
		zr, err := zlib.NewReader(br)
		if err != nil {
			return err
		}
		lr := &io.LimitedReader{R: zr, N: int64(size) + 1}
		full := size
		if kind == 6 || kind == 7 {
			if _, err = deltaSize(lr); err == nil {
				full, err = deltaSize(lr)
			}
		}
		if err == nil && full > limit-resolved {
			err = errors.New("Git delta expands beyond quota")
		}
		if err == nil {
			_, err = io.Copy(io.Discard, lr)
		}
		closeErr := zr.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		if lr.N != 1 {
			return errors.New("invalid inflated Git object length")
		}
		resolved += full
	}
	if _, err := io.CopyN(io.Discard, br, hashBytes); err != nil {
		return err
	}
	if _, err := br.ReadByte(); err != io.EOF {
		return errors.New("trailing data in Git pack")
	}
	return nil
}
func deltaSize(r io.Reader) (uint64, error) {
	var n uint64
	var buf [1]byte
	for shift := 0; shift < 35; shift += 7 {
		if _, err := io.ReadFull(r, buf[:]); err != nil {
			return 0, err
		}
		n |= uint64(buf[0]&127) << shift
		if buf[0]&128 == 0 {
			return n, nil
		}
	}
	return 0, errors.New("invalid Git delta size")
}
