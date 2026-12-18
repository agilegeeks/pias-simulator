package reports

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/smallstep/pkcs7"
)

var ErrCMS = errors.New("semnatura CMS invalida")

// LoadCAPool loads the local CA bundle.
func LoadCAPool(path string) (*x509.CertPool, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	p := x509.NewCertPool()
	if !p.AppendCertsFromPEM(b) {
		return nil, errors.New("CA invalida")
	}
	return p, nil
}

// VerifyCMS checks an attached CMS SignedData (DER): signature, a single signer chained to
// the local CA at real time, and the signer fingerprint (must equal the session client
// certificate). It returns the signed content (the original XML bytes).
func VerifyCMS(der []byte, pool *x509.CertPool, wantFP string) ([]byte, error) {
	p7, err := pkcs7.Parse(der)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCMS, err)
	}
	if len(p7.Content) == 0 {
		return nil, fmt.Errorf("%w: continut atasat lipsa (se cere CMS atasat)", ErrCMS)
	}
	if len(p7.Signers) != 1 {
		return nil, fmt.Errorf("%w: se cere exact un semnatar", ErrCMS)
	}
	if err := p7.VerifyWithChainAtTime(pool, time.Now()); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCMS, err)
	}
	signer := p7.GetOnlySigner()
	if signer == nil {
		return nil, fmt.Errorf("%w: semnatar nedeterminat", ErrCMS)
	}
	sum := sha256.Sum256(signer.Raw)
	if hex.EncodeToString(sum[:]) != wantFP {
		return nil, fmt.Errorf("%w: semnatarul nu corespunde certificatului sesiunii", ErrCMS)
	}
	return p7.Content, nil
}
