package reports

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

var (
	ErrBase64   = errors.New("continut Base64 invalid")
	ErrZip      = errors.New("arhiva ZIP invalida sau cu structura nepermisa")
	ErrTooLarge = errors.New("limita de dimensiune depasita")
)

// DecodeBase64 decodes standard Base64 (ASCII whitespace is ignored) and enforces the
// decoded-size limit while reading, never materializing an unbounded buffer.
func DecodeBase64(s string, maxDecoded int64) ([]byte, error) {
	if int64(len(s)) > maxDecoded*4/3+64 {
		return nil, ErrTooLarge
	}
	clean := strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\r', '\n':
			return -1
		}
		return r
	}, s)
	if clean == "" {
		return nil, ErrBase64
	}
	dec := base64.NewDecoder(base64.StdEncoding, strings.NewReader(clean))
	out, err := io.ReadAll(io.LimitReader(dec, maxDecoded+1))
	if err != nil {
		return nil, ErrBase64
	}
	if int64(len(out)) > maxDecoded {
		return nil, ErrTooLarge
	}
	return out, nil
}

// ReadSingleMember opens an archive that must contain exactly one regular .xml member.
// It refuses directories, links, absolute or parent paths, backslashes, ambiguous names,
// nested archives and anything exceeding the decompression limit; CRC is verified.
func ReadSingleMember(data []byte, maxUncompressed int64) (name string, content []byte, err error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", nil, fmt.Errorf("%w: %v", ErrZip, err)
	}
	if len(zr.File) != 1 {
		return "", nil, fmt.Errorf("%w: se asteapta exact un membru", ErrZip)
	}
	f := zr.File[0]
	n := f.Name
	switch {
	case n == "", strings.HasSuffix(n, "/"), strings.HasPrefix(n, "/"), strings.Contains(n, "\\"), strings.Contains(n, ".."), strings.Contains(n, "/"), strings.ContainsRune(n, 0):
		return "", nil, fmt.Errorf("%w: nume de membru nepermis", ErrZip)
	}
	if !strings.HasSuffix(strings.ToLower(n), ".xml") {
		return "", nil, fmt.Errorf("%w: membrul trebuie sa aiba extensia .xml", ErrZip)
	}
	if !f.Mode().IsRegular() {
		return "", nil, fmt.Errorf("%w: membru neregulat", ErrZip)
	}
	if f.Method != zip.Store && f.Method != zip.Deflate {
		return "", nil, fmt.Errorf("%w: metoda de compresie nesuportata", ErrZip)
	}
	if f.UncompressedSize64 > uint64(maxUncompressed) {
		return "", nil, ErrTooLarge
	}
	rc, err := f.Open()
	if err != nil {
		return "", nil, fmt.Errorf("%w: %v", ErrZip, err)
	}
	defer rc.Close()
	out, err := io.ReadAll(io.LimitReader(rc, maxUncompressed+1))
	if err != nil {
		return "", nil, fmt.Errorf("%w: %v", ErrZip, err) // includes CRC mismatch
	}
	if int64(len(out)) > maxUncompressed {
		return "", nil, ErrTooLarge
	}
	if bytes.HasPrefix(out, []byte("PK\x03\x04")) {
		return "", nil, fmt.Errorf("%w: arhive imbricate", ErrZip)
	}
	return n, out, nil
}

// BuildZip creates a deterministic archive with a single member (fixed timestamp).
func BuildZip(name string, content []byte) ([]byte, error) {
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	h := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	h.SetMode(0o644)
	w, err := zw.CreateHeader(h)
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(content); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
