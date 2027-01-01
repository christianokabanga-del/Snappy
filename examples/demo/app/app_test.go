package app_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/christianokabanga-del/Snappy/examples/demo/app"
)

func TestDemoAppServesPagesAndActions(t *testing.T) {
	srv := httptest.NewServer(app.New().Handler())
	defer srv.Close()

	for path, want := range map[string]string{
		"/":         "Welcome to Snappy",
		"/settings": "Save via Go",
		"/about":    "About Snappy Demo",
		"/api/info": `"title":"Snappy Demo"`,
	} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("GET %s status = %d", path, resp.StatusCode)
		}
		if !strings.Contains(string(body), want) {
			t.Errorf("GET %s missing %q", path, want)
		}
	}

	resp, err := http.Post(srv.URL+"/__snappy/invoke/demo.increment",
		"application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(body), `"count":1`) {
		t.Errorf("demo.increment = %s", body)
	}
}
