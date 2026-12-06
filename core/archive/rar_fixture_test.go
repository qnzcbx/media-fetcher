package archive

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"hash/crc32"
	"slices"
)

type rar5FixtureFile struct {
	Name        string
	IsDir       bool
	Data        []byte
	LinkType    byte // 0=none, 1=unix symlink, 4=hardlink
	LinkTarget  string
	Password    string // 若非空则按 RAR5 AES-256-CBC 加密该文件数据
	UnknownSize bool
}

func appendUvarint(dst []byte, v uint64) []byte {
	var tmp [10]byte
	n := binary.PutUvarint(tmp[:], v)
	return append(dst, tmp[:n]...)
}

func rar5CalcKeys(pass, salt []byte, kdfPow int) [][]byte {
	prf := hmac.New(sha256.New, pass)
	_, _ = prf.Write(salt)
	_, _ = prf.Write([]byte{0, 0, 0, 1})
	t := prf.Sum(nil)
	u := slices.Clone(t)
	kdfCount := (1 << uint(kdfPow)) - 1
	keys := make([][]byte, 3)
	for i, iter := range []int{kdfCount, 16, 16} {
		for iter > 0 {
			prf.Reset()
			_, _ = prf.Write(u)
			u = prf.Sum(u[:0])
			for j := range u {
				t[j] ^= u[j]
			}
			iter--
		}
		keys[i] = slices.Clone(t)
	}
	pwcheck := keys[2]
	for i, v := range pwcheck[8:] {
		pwcheck[i&7] ^= v
	}
	pwcheck = pwcheck[:8]
	sum := sha256.Sum256(pwcheck)
	pwcheck = append(pwcheck, sum[:4]...)
	keys[2] = pwcheck
	return keys
}

func buildRAR5BlockParts(htype, flags uint64, extra, body, data []byte) (header, payload []byte) {
	var hdr []byte
	hdr = appendUvarint(hdr, htype)
	if len(extra) > 0 {
		flags |= 0x0001
	}
	if len(data) > 0 {
		flags |= 0x0002
	}
	hdr = appendUvarint(hdr, flags)
	if len(extra) > 0 {
		hdr = appendUvarint(hdr, uint64(len(extra)))
	}
	if len(data) > 0 {
		hdr = appendUvarint(hdr, uint64(len(data)))
	}
	hdr = append(hdr, body...)
	hdr = append(hdr, extra...)

	var withSize []byte
	withSize = appendUvarint(withSize, uint64(len(hdr)))
	withSize = append(withSize, hdr...)

	var out bytes.Buffer
	_ = binary.Write(&out, binary.LittleEndian, crc32.ChecksumIEEE(withSize))
	out.Write(withSize)
	return out.Bytes(), data
}

func buildRAR5Block(htype, flags uint64, extra, body, data []byte) []byte {
	h, p := buildRAR5BlockParts(htype, flags, extra, body, data)
	return append(h, p...)
}

func encryptRAR5AES(key, iv, plain []byte) []byte {
	paddedLen := len(plain)
	if rem := paddedLen % aes.BlockSize; rem != 0 {
		paddedLen += aes.BlockSize - rem
	}
	if paddedLen == 0 {
		paddedLen = aes.BlockSize
	}
	buf := make([]byte, paddedLen)
	copy(buf, plain)
	block, _ := aes.NewCipher(key)
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(buf, buf)
	return buf
}

func buildRAR5ExtraField(ftype uint64, payload []byte) []byte {
	var rec []byte
	rec = appendUvarint(rec, ftype)
	rec = append(rec, payload...)
	var out []byte
	out = appendUvarint(out, uint64(len(rec)))
	out = append(out, rec...)
	return out
}

func buildRAR5FileBlockParts(f rar5FixtureFile, dataChunk []byte, blockFlags uint64, fileCRC uint32, isFirst bool) (header, payload []byte) {
	var fflags uint64
	if f.IsDir {
		fflags |= 0x0001
	} else {
		fflags |= 0x0004 // has CRC32
		if f.UnknownSize {
			fflags |= 0x0008
		}
	}
	var body []byte
	body = appendUvarint(body, fflags)
	if f.IsDir || f.UnknownSize {
		body = appendUvarint(body, 0)
	} else {
		body = appendUvarint(body, uint64(len(f.Data)))
	}
	if f.IsDir {
		body = appendUvarint(body, 0x10) // Windows dir attr
	} else {
		body = appendUvarint(body, 0x20) // Windows archive attr
	}
	if !f.IsDir {
		var crcBytes [4]byte
		binary.LittleEndian.PutUint32(crcBytes[:], fileCRC)
		body = append(body, crcBytes[:]...)
	}
	body = appendUvarint(body, 0) // compression info: store (method 0)
	body = appendUvarint(body, 0) // HostOS Windows
	body = appendUvarint(body, uint64(len(f.Name)))
	body = append(body, []byte(f.Name)...)

	var extra []byte
	payload = dataChunk
	if f.Password != "" && !f.IsDir {
		salt := []byte("0123456789abcdef")
		iv := []byte("fedcba9876543210")
		kdfPow := 4 // 16 iterations for fast deterministic tests
		keys := rar5CalcKeys([]byte(f.Password), salt, kdfPow)
		if isFirst {
			payload = encryptRAR5AES(keys[0], iv, dataChunk)
		}
		var cryptData []byte
		cryptData = appendUvarint(cryptData, 0) // version 0 (AES-256)
		cryptData = appendUvarint(cryptData, 1) // password check present
		cryptData = append(cryptData, byte(kdfPow))
		cryptData = append(cryptData, salt...)
		cryptData = append(cryptData, iv...)
		cryptData = append(cryptData, keys[2]...)
		extra = append(extra, buildRAR5ExtraField(1, cryptData)...)
	}
	if f.LinkType != 0 {
		var redir []byte
		redir = appendUvarint(redir, uint64(f.LinkType))
		redir = appendUvarint(redir, 0)
		redir = appendUvarint(redir, uint64(len(f.LinkTarget)))
		redir = append(redir, []byte(f.LinkTarget)...)
		extra = append(extra, buildRAR5ExtraField(5, redir)...)
	}
	return buildRAR5BlockParts(2, blockFlags, extra, body, payload)
}

func buildRAR5FileBlock(f rar5FixtureFile, dataChunk []byte, blockFlags uint64, fileCRC uint32, isFirst bool) []byte {
	h, p := buildRAR5FileBlockParts(f, dataChunk, blockFlags, fileCRC, isFirst)
	return append(h, p...)
}

func buildRAR5Archive(files []rar5FixtureFile, headerPassword string) []byte {
	var out bytes.Buffer
	out.Write(magicRAR5)

	var encKey []byte
	if headerPassword != "" {
		salt := []byte("hdrsalt012345678")
		kdfPow := 4
		keys := rar5CalcKeys([]byte(headerPassword), salt, kdfPow)
		encKey = keys[0]
		var eb []byte
		eb = appendUvarint(eb, 0) // version 0
		eb = appendUvarint(eb, 1) // pwcheck present
		eb = append(eb, byte(kdfPow))
		eb = append(eb, salt...)
		eb = append(eb, keys[2]...)
		out.Write(buildRAR5Block(4, 0, nil, eb, nil))
	}

	writeBlock := func(hdr, payload []byte) {
		if encKey == nil {
			out.Write(hdr)
			out.Write(payload)
			return
		}
		iv := []byte("hdriv01234567890")
		out.Write(iv)
		out.Write(encryptRAR5AES(encKey, iv, hdr))
		out.Write(payload)
	}

	// Main archive header
	hMain, pMain := buildRAR5BlockParts(1, 0, nil, appendUvarint(nil, 0), nil)
	writeBlock(hMain, pMain)
	for _, f := range files {
		crc := crc32.ChecksumIEEE(f.Data)
		hf, pf := buildRAR5FileBlockParts(f, f.Data, 0, crc, true)
		writeBlock(hf, pf)
	}
	// End of archive header
	hEnd, pEnd := buildRAR5BlockParts(5, 0, nil, appendUvarint(nil, 0), nil)
	writeBlock(hEnd, pEnd)
	return out.Bytes()
}

// buildRAR5TwoVolumeArchive 构造真实的双分卷 RAR5 压缩包（单个文件跨越 part1 与 part2）。
func buildRAR5TwoVolumeArchive(f rar5FixtureFile, splitAt int) (vol1, vol2 []byte) {
	crc := crc32.ChecksumIEEE(f.Data)
	part1Data := f.Data[:splitAt]
	part2Data := f.Data[splitAt:]

	var b1 bytes.Buffer
	b1.Write(magicRAR5)
	// Main header: multi-volume (0x01) + volnum (0x02), volnum=0
	m1 := appendUvarint(nil, 0x01|0x02)
	m1 = appendUvarint(m1, 0)
	b1.Write(buildRAR5Block(1, 0, nil, m1, nil))
	// File block part 1: block5DataNotLast (0x10)
	b1.Write(buildRAR5FileBlock(f, part1Data, 0x0010, crc, true))
	// End block: endArc5NotLast (0x01)
	b1.Write(buildRAR5Block(5, 0, nil, appendUvarint(nil, 0x01), nil))

	var b2 bytes.Buffer
	b2.Write(magicRAR5)
	// Main header: multi-volume + volnum=1
	m2 := appendUvarint(nil, 0x01|0x02)
	m2 = appendUvarint(m2, 1)
	b2.Write(buildRAR5Block(1, 0, nil, m2, nil))
	// File block part 2: block5DataNotFirst (0x08)
	b2.Write(buildRAR5FileBlock(f, part2Data, 0x0008, crc, false))
	// End block: last volume (0)
	b2.Write(buildRAR5Block(5, 0, nil, appendUvarint(nil, 0), nil))

	return b1.Bytes(), b2.Bytes()
}
