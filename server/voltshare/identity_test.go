package voltshare

import (
	"encoding/base64"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	controllerIDFormat = regexp.MustCompile(`^VS-[0-9A-HJKMNP-TV-Z]{12}$`)
	pairingCodeFormat  = regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{8}$`)
)

func TestIdentityFormats(t *testing.T) {
	seenIDs := make(map[string]bool)
	seenSecrets := make(map[string]bool)

	for range 200 {
		id := newControllerID()
		assert.Regexp(t, controllerIDFormat, id)
		assert.False(t, seenIDs[id], "controller id repeated")
		seenIDs[id] = true

		secret := newSecret()
		assert.Len(t, secret, 43)
		decoded, err := base64.RawURLEncoding.DecodeString(secret)
		require.NoError(t, err)
		assert.Len(t, decoded, 32)
		assert.False(t, seenSecrets[secret], "secret repeated")
		seenSecrets[secret] = true

		assert.Regexp(t, pairingCodeFormat, newPairingCode())
	}
}

func TestCrockfordAlphabet(t *testing.T) {
	assert.Len(t, crockfordAlphabet, 32)
	assert.Regexp(t, regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{32}$`), crockfordAlphabet)
}

func TestRandomCrockfordUsesWholeAlphabet(t *testing.T) {
	seen := make(map[rune]bool)
	for _, char := range randomCrockford(4000) {
		seen[char] = true
	}
	assert.Len(t, seen, 32)
}

func TestQRPayload(t *testing.T) {
	assert.Equal(t, "voltshare://pair?c=VS-0123456789AB&p=ABCD1234", qrPayload("VS-0123456789AB", "ABCD1234"))
}
