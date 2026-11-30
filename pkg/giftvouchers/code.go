package giftvouchers

import (
	"crypto/rand"
	"math/big"
	"strings"
)

// codeAlphabet leaves out the characters mistaken for others: 0 and O, 1, I and L.
const codeAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

// Codes are of codeGroups groups of codeGroupLength characters.
const (
	codeGroups      = 4
	codeGroupLength = 4
)

// newCode returns a random code, normalized.
func newCode() (string, error) {
	code := make([]byte, codeGroups*codeGroupLength)
	max := big.NewInt(int64(len(codeAlphabet)))
	for i := range code {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		code[i] = codeAlphabet[n.Int64()]
	}
	return string(code), nil
}

// NormalizeCode returns the code as stored, whatever its case, spaces and dashes.
func NormalizeCode(code string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '-' || r == ' ' || r == '\t' || r == '\n' || r == '\r':
			return -1
		case r >= 'a' && r <= 'z':
			return r - 'a' + 'A'
		}
		return r
	}, code)
}

// DisplayCode returns the normalized code in groups separated by dashes.
func DisplayCode(code string) string {
	var groups []string
	for len(code) > codeGroupLength {
		groups = append(groups, code[:codeGroupLength])
		code = code[codeGroupLength:]
	}
	return strings.Join(append(groups, code), "-")
}
