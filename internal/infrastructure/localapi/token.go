package localapi

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
)

func randomToken() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", errors.New("generate local api token")
	}
	return hex.EncodeToString(buf), nil
}
