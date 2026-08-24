package domain

import (
	"encoding/json"
	"testing"
	"time"
)

func TestConfigurationCanonicalizationAndPublication(t *testing.T) {
	now := time.Date(2026, 8, 23, 11, 0, 0, 0, time.UTC)
	first, err := NewConfiguration("stable", "Initial", "alice", 1,
		json.RawMessage(`{"z":2,"a":1}`), 1024, now)
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewConfiguration("stable", "Initial", "alice", 2,
		json.RawMessage(`{ "a": 1, "z": 2 }`), 1024, now)
	if err != nil {
		t.Fatal(err)
	}
	if first.Digest != second.Digest {
		t.Fatalf("equivalent JSON has different digests: %s != %s", first.Digest, second.Digest)
	}
	changed, err := first.Publish(now.Add(time.Minute))
	if err != nil || !changed || first.State != ConfigurationPublished {
		t.Fatalf("publish: changed=%v state=%s err=%v", changed, first.State, err)
	}
	changed, err = first.Publish(now.Add(2 * time.Minute))
	if err != nil || changed {
		t.Fatalf("second publish was not idempotent: changed=%v err=%v", changed, err)
	}
	if err := first.Replace("Changed", json.RawMessage(`{"a":2}`), 1024, now); err == nil {
		t.Fatal("published configuration was mutable")
	}
}

func TestConfigurationRequiresSingleJSONObject(t *testing.T) {
	now := time.Now().UTC()
	invalid := []json.RawMessage{
		json.RawMessage(`null`),
		json.RawMessage(`[1,2]`),
		json.RawMessage(`{"ok":true} {"extra":true}`),
	}
	for _, document := range invalid {
		if _, err := NewConfiguration("stable", "", "test", 1, document, 1024, now); err == nil {
			t.Fatalf("invalid document accepted: %s", document)
		}
	}
}
