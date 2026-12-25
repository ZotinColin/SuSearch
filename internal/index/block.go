package index

import (
	"encoding/binary"
	"errors"

	"github.com/golang/snappy"
)

type unit [2]string

const maxBlockBytes = 8 << 20

var errBlock = errors.New("索引正文数据损坏，请重建索引")

// Pairs of length-prefixed UTF-8 strings preserve every separator in a
// spreadsheet row and avoid per-cell escaping or reflection.
func pack(units []unit) []byte {
	size := 0
	for _, u := range units {
		size += len(u[0]) + len(u[1]) + 4
	}
	data := make([]byte, 0, size)
	for _, u := range units {
		for _, s := range u {
			data = binary.AppendUvarint(data, uint64(len(s)))
			data = append(data, s...)
		}
	}
	return data
}

type rawUnit [2][]byte

// A query owns its scratch space. Rows borrow the current block until the
// next decode; convert only the selected rows and preview text to strings.
type blockDecoder struct {
	buf  []byte
	rows []rawUnit
}

func (d *blockDecoder) decode(blob []byte) ([]rawUnit, error) {
	size, err := snappy.DecodedLen(blob)
	if err != nil || size == 0 || size > maxBlockBytes {
		return nil, errBlock
	}
	data, err := snappy.Decode(d.buf, blob)
	if err != nil {
		return nil, errBlock
	}
	// Keep ordinary blocks reusable, but release unusually large pages.
	if size > len(d.buf) && size <= 64<<10 {
		d.buf = data
	}
	clear(d.rows)
	d.rows = d.rows[:0]
	for len(data) > 0 {
		if len(d.rows) == 256 {
			return nil, errBlock
		}
		var u rawUnit
		for i := range u {
			length, n := binary.Uvarint(data)
			if n <= 0 || length > uint64(len(data)-n) {
				return nil, errBlock
			}
			data = data[n:]
			u[i] = data[:length]
			data = data[length:]
		}
		d.rows = append(d.rows, u)
	}
	return d.rows, nil
}
