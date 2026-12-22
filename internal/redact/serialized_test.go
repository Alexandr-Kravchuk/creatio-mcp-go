package redact

import (
	"encoding/json"
	"testing"
)

func TestSerializedTextRedactsInTheSpellingClioUses(t *testing.T) {
	envelope := func(message string) string {
		encoded, err := json.Marshal(map[string]any{"success": false, "error": message})
		if err != nil {
			t.Fatal(err)
		}
		return string(encoded)
	}
	for message, want := range map[string]string{
		// clio 8.1.0.142 answers this one with the placeholder: the escaped quotes read as a UNC path.
		`should have format \"Vendor.Name\"". Call get-guidance`: `should have format [redacted-path] Call get-guidance`,
		`read "C:\work\page.js" failed`:                          `read "[redacted-path] failed`,
		`pwd="hidden" refused`:                                   `pwd=[redacted] refused`,
		`nothing — to 'hide'`:                                    `nothing — to 'hide'`,
	} {
		var got struct{ Error string }
		redacted := SerializedText(envelope(message))
		if err := json.Unmarshal([]byte(redacted), &got); err != nil {
			t.Errorf("%s: %q is not JSON: %v", message, redacted, err)
		} else if got.Error != want {
			t.Errorf("%s:\n got %s\nwant %s", message, got.Error, want)
		}
	}
	if unchanged := envelope("it's fine"); SerializedText(unchanged) != unchanged {
		t.Error("a text without secrets must keep its spelling")
	}
	if got := SerializedText("not JSON: https://host/x"); got != "not JSON: [redacted-uri]" {
		t.Errorf("plain text: %s", got)
	}
}
