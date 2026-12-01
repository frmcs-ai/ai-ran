// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package runtime

import (
	"errors"
	"fmt"
)

// X.691 §10.9.3.8 fragmentation: length determinants ≥ 16384 are
// encoded as one or more 16K-multiple fragments, each prefixed by a
// "11" + 6-bit chunk count (1..4 → 16K..64K of payload), followed by
// a final partial fragment that uses the normal short/long-form
// length encoding.
//
// The length-determinant prefix and the content are interleaved in
// the fragmented form, which is why the unfragmented PutLengthDeterminant /
// GetLengthDeterminant primitives can't handle it on their own.
// Callers that produce variable-length structures (OCTET STRING,
// BIT STRING, SEQUENCE OF, character strings) call the helpers below
// when the input may exceed 16383.

// fragmentChunkBytes is the size of one 16K block.
const fragmentChunkBytes = 16 * 1024

// fragmentThreshold is the length at/above which fragmentation must
// be used (X.691 §10.9.3.8.2).
const fragmentThreshold uint64 = fragmentChunkBytes

// writeFragmentPrefix emits the leading `11` + 6-bit count for one
// 16K fragment. count must be in [1, 4].
func (p *PerBitData) writeFragmentPrefix(count uint64) error {
	if count < 1 || count > 4 {
		return fmt.Errorf("fragment prefix count %d out of range", count)
	}
	if err := p.PutBits(0b11, 2); err != nil {
		return err
	}
	return p.PutBits(count, 6)
}

// PutOctetStringFragmented writes an OCTET STRING using the
// fragmented length-determinant form. Used by PutOctetString when
// the payload is ≥ 16384 bytes.
func (p *PerBitData) PutOctetStringFragmented(data []byte) error {
	offset := 0
	remaining := uint64(len(data))
	for remaining >= fragmentThreshold {
		count := remaining / fragmentThreshold
		if count > 4 {
			count = 4
		}
		if err := p.writeFragmentPrefix(count); err != nil {
			return err
		}
		if p.Aligned {
			if err := p.AlignToByte(); err != nil {
				return err
			}
		}
		chunk := int(count * fragmentThreshold)
		for _, b := range data[offset : offset+chunk] {
			if err := p.PutBits(uint64(b), 8); err != nil {
				return err
			}
		}
		offset += chunk
		remaining -= uint64(chunk)
	}
	// Final partial fragment with short/long form length.
	if err := p.putUnconstrainedShortLong(remaining); err != nil {
		return err
	}
	if p.Aligned && remaining > 0 {
		if err := p.AlignToByte(); err != nil {
			return err
		}
	}
	for _, b := range data[offset:] {
		if err := p.PutBits(uint64(b), 8); err != nil {
			return err
		}
	}
	return nil
}

// GetOctetStringFragmented reads an OCTET STRING in fragmented form,
// when the leading length determinant has indicated fragmentation
// (prefix `11`). The first prefix has already been consumed by the
// caller; `firstCount` is the count from that prefix.
func (p *PerBitData) GetOctetStringFragmented(firstCount uint64) ([]byte, error) {
	if firstCount < 1 || firstCount > 4 {
		return nil, fmt.Errorf("fragment first count %d out of range", firstCount)
	}
	out := make([]byte, 0, int(firstCount)*fragmentChunkBytes*2)
	count := firstCount
	for {
		if p.Aligned {
			if err := p.AlignReadToByte(); err != nil {
				return nil, err
			}
		}
		chunkBytes := int(count) * fragmentChunkBytes
		if uint64(len(out)+chunkBytes) > maxAllocLen {
			return nil, fmt.Errorf("GetOctetStringFragmented: accumulated length exceeds max %d", maxAllocLen)
		}
		for i := 0; i < chunkBytes; i++ {
			v, err := p.GetBits(8)
			if err != nil {
				return nil, err
			}
			out = append(out, byte(v))
		}
		// Probe next length determinant.
		next, isFrag, err := p.peekFragmentOrLength()
		if err != nil {
			return nil, err
		}
		if !isFrag {
			// Final partial fragment.
			if p.Aligned && next > 0 {
				if err := p.AlignReadToByte(); err != nil {
					return nil, err
				}
			}
			for i := uint64(0); i < next; i++ {
				v, err := p.GetBits(8)
				if err != nil {
					return nil, err
				}
				out = append(out, byte(v))
			}
			return out, nil
		}
		count = next
	}
}

// putUnconstrainedShortLong writes a length determinant in the
// non-fragmented unconstrained / semi-constrained form: short form
// (<128) or long form (<16384).
func (p *PerBitData) putUnconstrainedShortLong(length uint64) error {
	if p.Aligned {
		if err := p.AlignToByte(); err != nil {
			return err
		}
	}
	switch {
	case length < 128:
		if err := p.PutBits(0, 1); err != nil {
			return err
		}
		return p.PutBits(length, 7)
	case length < 16384:
		if err := p.PutBits(0b10, 2); err != nil {
			return err
		}
		return p.PutBits(length, 14)
	}
	return errors.New("putUnconstrainedShortLong: length requires fragmentation")
}

// peekFragmentOrLength reads the next length-determinant prefix and
// returns (value, isFrag, err). When isFrag, value is the chunk
// count (1..4); otherwise value is the short/long form length.
func (p *PerBitData) peekFragmentOrLength() (uint64, bool, error) {
	if p.Aligned {
		if err := p.AlignReadToByte(); err != nil {
			return 0, false, err
		}
	}
	first, err := p.GetBits(1)
	if err != nil {
		return 0, false, err
	}
	if first == 0 {
		v, err := p.GetBits(7)
		return v, false, err
	}
	second, err := p.GetBits(1)
	if err != nil {
		return 0, false, err
	}
	if second == 0 {
		v, err := p.GetBits(14)
		return v, false, err
	}
	// Both bits set — fragmented form. Read 6-bit count.
	count, err := p.GetBits(6)
	if err != nil {
		return 0, false, err
	}
	return count, true, nil
}
