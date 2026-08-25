package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestConfigurationPreservesLargeJSONIntegers(t *testing.T) {
	router := testRouter(t)
	body := []byte(`{"channel":"stable","description":"large device counter","document":{"sequence":9007199254740993,"limits":{"maximum":9223372036854775807}}}`)

	created := performRequest(router, http.MethodPost, "/api/configs", body, "")
	if created.Code != http.StatusCreated {
		t.Fatalf("create status=%d body=%s", created.Code, created.Body.String())
	}
	assertExactConfigurationIntegers(t, created.Body.Bytes())

	var envelope struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &envelope); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	loaded := performRequest(router, http.MethodGet, "/api/configs/"+envelope.Data.ID, nil, "")
	if loaded.Code != http.StatusOK {
		t.Fatalf("get status=%d body=%s", loaded.Code, loaded.Body.String())
	}
	assertExactConfigurationIntegers(t, loaded.Body.Bytes())
}

func assertExactConfigurationIntegers(t *testing.T, response []byte) {
	t.Helper()
	text := string(response)
	for _, want := range []string{`"sequence":9007199254740993`, `"maximum":9223372036854775807`} {
		if !strings.Contains(text, want) {
			t.Fatalf("configuration integer lost precision: want %s in %s", want, text)
		}
	}
}
