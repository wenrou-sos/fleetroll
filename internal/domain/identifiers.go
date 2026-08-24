package domain

import (
	"crypto/rand"
	"encoding/hex"
	"regexp"
	"strings"
)

var identifierPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9.-]{0,62}[a-z0-9])?$`)

func ValidateIdentifier(field, value string) error {
	if !identifierPattern.MatchString(value) {
		return Validation("invalid_identifier", "identifier format is invalid", map[string]string{
			field: "use 1-64 lowercase letters, digits, dots, or hyphens",
		})
	}
	return nil
}

func NewID(prefix string) string {
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		panic("cryptographic random source unavailable: " + err.Error())
	}
	return prefix + "_" + hex.EncodeToString(raw[:])
}

func NormalizeActor(actor string) string {
	actor = strings.TrimSpace(actor)
	if actor == "" {
		return "system"
	}
	if len(actor) > 100 {
		return actor[:100]
	}
	return actor
}
