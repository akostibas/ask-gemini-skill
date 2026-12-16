package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const secretKey = "SECRET-KEY-must-not-leak"

// Regression for #9: Go's network errors quote the request URL, so the key
// must never be in a URL.
func TestAPIKeyNeverInNetworkErrors(t *testing.T) {
	dead := httptest.NewServer(http.NotFoundHandler())
	deadURL := dead.URL
	dead.Close()

	origs := []*string{&apiBaseURL, &uploadBaseURL, &fileBaseURL, &decisionsURL, &interactionsURL}
	saved := make([]string, len(origs))
	for i, p := range origs {
		saved[i] = *p
		*p = deadURL
	}
	t.Cleanup(func() {
		for i, p := range origs {
			*p = saved[i]
		}
	})

	f := filepath.Join(t.TempDir(), "x.txt")
	os.WriteFile(f, []byte("hi"), 0o600)
	conv := &Conversation{Messages: []Content{{Role: "user", Parts: []Part{{Text: "q"}}}}}

	calls := map[string]func() error{
		"callGemini": func() error { _, err := callGemini(secretKey, "m", conv, "", nil, false); return err },
		"uploadFile": func() error { _, err := uploadFile(secretKey, f); return err },
		"waitForActive": func() error {
			return waitForActive(secretKey, &FileResource{Name: "files/abc", State: "PROCESSING"})
		},
		"callDecisions": func() error { _, err := callDecisions(secretKey, decisionRequest{Model: "m"}); return err },
		"callOmni":      func() error { _, _, err := callOmni(secretKey, "m", "p", nil, "720p"); return err },
	}
	for name, call := range calls {
		err := call()
		if err == nil {
			t.Errorf("%s: expected a network error", name)
			continue
		}
		if strings.Contains(err.Error(), secretKey) {
			t.Errorf("%s leaked the API key: %v", name, err)
		}
	}
}

func TestCallGeminiSendsKeyInHeader(t *testing.T) {
	withMockAPI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-goog-api-key") != secretKey {
			t.Errorf("x-goog-api-key header = %q", r.Header.Get("x-goog-api-key"))
		}
		if r.URL.RawQuery != "" {
			t.Errorf("unexpected query string %q", r.URL.RawQuery)
		}
		w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"ok"}]}}]}`))
	})
	conv := &Conversation{Messages: []Content{{Role: "user", Parts: []Part{{Text: "q"}}}}}
	if _, err := callGemini(secretKey, "m", conv, "", nil, false); err != nil {
		t.Fatal(err)
	}
}
