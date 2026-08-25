package domain

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

type ConfigurationState string

const (
	ConfigurationDraft     ConfigurationState = "draft"
	ConfigurationPublished ConfigurationState = "published"
)

type Configuration struct {
	ID          string             `json:"id"`
	Channel     string             `json:"channel"`
	Revision    int                `json:"revision"`
	Description string             `json:"description"`
	Document    json.RawMessage    `json:"document"`
	Digest      string             `json:"digest"`
	State       ConfigurationState `json:"state"`
	Author      string             `json:"author"`
	CreatedAt   time.Time          `json:"created_at"`
	UpdatedAt   time.Time          `json:"updated_at"`
	PublishedAt *time.Time         `json:"published_at,omitempty"`
}

func NewConfiguration(channel, description, author string, revision int, document json.RawMessage, maxBytes int, now time.Time) (Configuration, error) {
	channel = strings.TrimSpace(strings.ToLower(channel))
	if err := ValidateIdentifier("channel", channel); err != nil {
		return Configuration{}, err
	}
	if revision < 1 {
		return Configuration{}, Validation("invalid_revision", "configuration revision is invalid", map[string]string{
			"revision": "must be positive",
		})
	}
	if len(strings.TrimSpace(description)) > 300 {
		return Configuration{}, Validation("description_too_long", "description is too long", map[string]string{
			"description": "must contain at most 300 characters",
		})
	}
	canonical, digest, err := CanonicalDocument(document, maxBytes)
	if err != nil {
		return Configuration{}, err
	}
	return Configuration{
		ID:          NewID("cfg"),
		Channel:     channel,
		Revision:    revision,
		Description: strings.TrimSpace(description),
		Document:    canonical,
		Digest:      digest,
		State:       ConfigurationDraft,
		Author:      NormalizeActor(author),
		CreatedAt:   now.UTC(),
		UpdatedAt:   now.UTC(),
	}, nil
}

func CanonicalDocument(document json.RawMessage, maxBytes int) (json.RawMessage, string, error) {
	if len(document) == 0 {
		return nil, "", Validation("empty_document", "configuration document is required", map[string]string{
			"document": "must be a JSON object",
		})
	}
	if len(document) > maxBytes {
		return nil, "", Validation("document_too_large", "configuration document is too large", map[string]string{
			"document": fmt.Sprintf("must be at most %d bytes", maxBytes),
		})
	}
	decoder := json.NewDecoder(bytes.NewReader(document))
	// UseNumber preserves the original textual form of JSON numbers so that
	// integers larger than 2^53 (the limit of float64 precision) survive the
	// decode/re-encode round trip. Without this, every JSON number becomes a
	// float64, and adjacent large integers such as 9007199254740992 and
	// 9007199254740993 collapse to the same value, corrupting the stored
	// configuration document and its digest.
	decoder.UseNumber()
	var value map[string]any
	if err := decoder.Decode(&value); err != nil {
		return nil, "", Validation("invalid_document", "configuration document is invalid JSON", map[string]string{
			"document": err.Error(),
		})
	}
	if value == nil {
		return nil, "", Validation("invalid_document", "configuration document must be an object", map[string]string{
			"document": "null is not allowed",
		})
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, "", Validation("invalid_document", "configuration document has trailing JSON", nil)
	}
	canonical, err := json.Marshal(value)
	if err != nil {
		return nil, "", Internal("encode canonical configuration", err)
	}
	sum := sha256.Sum256(canonical)
	return canonical, "sha256:" + hex.EncodeToString(sum[:]), nil
}

func (c *Configuration) Replace(description string, document json.RawMessage, maxBytes int, now time.Time) error {
	if c.State != ConfigurationDraft {
		return InvalidState("configuration_immutable", "published configurations cannot be changed")
	}
	canonical, digest, err := CanonicalDocument(document, maxBytes)
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(description)) > 300 {
		return Validation("description_too_long", "description is too long", nil)
	}
	c.Description = strings.TrimSpace(description)
	c.Document = canonical
	c.Digest = digest
	c.UpdatedAt = now.UTC()
	return nil
}

func (c *Configuration) Publish(now time.Time) (bool, error) {
	if c.State == ConfigurationPublished {
		return false, nil
	}
	if c.State != ConfigurationDraft {
		return false, InvalidState("configuration_not_draft", "only draft configurations can be published")
	}
	publishedAt := now.UTC()
	c.State = ConfigurationPublished
	c.PublishedAt = &publishedAt
	c.UpdatedAt = publishedAt
	return true, nil
}
