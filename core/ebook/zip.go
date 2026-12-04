package ebook

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io"
)

// checkDirectory 校验实际中央目录条目数，再交给 archive/zip 分配条目对象。
func checkDirectory(src io.ReaderAt, size int64) (string, error) {
	const endLength = 22
	if size < endLength || size > maxArchive {
		return "", invalidBook
	}
	tail := make([]byte, int(min(size, endLength+65535)))
	if _, err := src.ReadAt(tail, size-int64(len(tail))); err != nil {
		return "", invalidBook
	}
	end := len(tail) - endLength
	for ; end >= 0; end-- {
		record := tail[end:]
		if bytes.HasPrefix(record, []byte("PK\x05\x06")) {
			if int(binary.LittleEndian.Uint16(record[20:])) != len(record)-endLength {
				return "", invalidBook
			}
			break
		}
	}
	if end < 0 {
		return "", invalidBook
	}
	record := tail[end:]
	count := int(binary.LittleEndian.Uint16(record[10:]))
	offset := int64(binary.LittleEndian.Uint32(record[16:]))
	length := int64(binary.LittleEndian.Uint32(record[12:]))
	if count == 0 || count > maxEntries || length > 16<<20 || offset+length != size-int64(len(tail)-end) ||
		binary.LittleEndian.Uint32(record[4:]) != 0 || int(binary.LittleEndian.Uint16(record[8:])) != count {
		return "", invalidBook
	}
	digest := sha256.New()
	reader := bufio.NewReader(io.TeeReader(io.NewSectionReader(src, offset, length), digest))
	var header [46]byte
	for range count {
		if _, err := io.ReadFull(reader, header[:]); err != nil || !bytes.HasPrefix(header[:], []byte("PK\x01\x02")) {
			return "", invalidBook
		}
		name := int(binary.LittleEndian.Uint16(header[28:]))
		extra := int(binary.LittleEndian.Uint16(header[30:]))
		comment := int(binary.LittleEndian.Uint16(header[32:]))
		if name == 0 || name > 2048 || binary.LittleEndian.Uint16(header[34:]) != 0 {
			return "", invalidBook
		}
		if _, err := reader.Discard(name + extra + comment); err != nil {
			return "", invalidBook
		}
	}
	if _, err := reader.ReadByte(); err != io.EOF {
		return "", invalidBook
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}
