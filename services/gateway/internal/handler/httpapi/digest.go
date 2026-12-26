package httpapi

import (
	"bytes"
	"crypto/md5"
	"encoding/base64"
	"hash"
	"io"

	domainerrors "github.com/alesplll/grask/services/gateway/internal/errors/domain_errors"
)

// Content-MD5 is an optional wire checksum, independent of SigV4 and the ETag.
type md5Body struct {
	io.ReadCloser
	sum  hash.Hash
	want []byte
}

func verifyMD5(body io.ReadCloser, value string) (io.ReadCloser, bool) {
	want, err := base64.StdEncoding.Strict().DecodeString(value)
	if err != nil || len(want) != md5.Size {
		return nil, false
	}
	return &md5Body{body, md5.New(), want}, true
}
func (b *md5Body) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.sum.Write(p[:n])
	if err == io.EOF && !bytes.Equal(b.sum.Sum(nil), b.want) {
		return 0, domainerrors.ErrBadDigest
	}
	return n, err
}
