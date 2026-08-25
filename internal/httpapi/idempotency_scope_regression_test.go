package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestIdempotencyKeysAreIsolatedByEndpoint(t *testing.T) {
	router := testRouter(t)
	key := "shared-operation-0001"

	deviceBody := []byte(`{"id":"gateway-scope","name":"Scope Gateway","labels":{"site":"lab"}}`)
	device := performRequest(router, http.MethodPost, "/api/devices", deviceBody, key)
	if device.Code != http.StatusCreated {
		t.Fatalf("create device status=%d body=%s", device.Code, device.Body.String())
	}

	configBody := []byte(`{"channel":"stable","description":"scope test","document":{"enabled":true}}`)
	config := performRequest(router, http.MethodPost, "/api/configs", configBody, key)
	if config.Code != http.StatusCreated {
		t.Fatalf("create config status=%d body=%s", config.Code, config.Body.String())
	}
	if strings.Contains(config.Body.String(), "idempotency_key_reused") {
		t.Fatalf("key from another endpoint caused a conflict: %s", config.Body.String())
	}
	var envelope struct {
		Data struct {
			ID      string `json:"id"`
			Channel string `json:"channel"`
		} `json:"data"`
	}
	if err := json.Unmarshal(config.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode config response: %v", err)
	}
	if envelope.Data.ID == "" || envelope.Data.Channel != "stable" {
		t.Fatalf("unexpected config response: %s", config.Body.String())
	}

	replay := performRequest(router, http.MethodPost, "/api/configs", configBody, key)
	if replay.Code != http.StatusCreated || replay.Header().Get("Idempotency-Replayed") != "true" {
		t.Fatalf("config replay status=%d replay=%q body=%s", replay.Code,
			replay.Header().Get("Idempotency-Replayed"), replay.Body.String())
	}
}
