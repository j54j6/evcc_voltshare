package voltshare

import (
	"crypto/rand"
	"encoding/base64"
)

const crockfordAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

func newControllerID() string {
	return "VS-" + randomCrockford(12)
}

func newSecret() string {
	buf := make([]byte, 32)
	_, _ = rand.Read(buf)
	return base64.RawURLEncoding.EncodeToString(buf)
}

func newPairingCode() string {
	return randomCrockford(8)
}

func qrPayload(controllerID, pairingCode string) string {
	return "voltshare://pair?c=" + controllerID + "&p=" + pairingCode
}

func randomCrockford(length int) string {
	buf := make([]byte, length)
	_, _ = rand.Read(buf)

	result := make([]byte, length)
	for i, b := range buf {
		result[i] = crockfordAlphabet[int(b)%len(crockfordAlphabet)]
	}
	return string(result)
}
