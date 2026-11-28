//go:build embedui

package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWebUIHomeLoadsFullTasksDocument(t *testing.T) {
	// The exported Next.js redirect shell skips the preference boot script.
	// A full document navigation must reach the tasks page before hydration.
	web := httptest.NewServer((&Server{}).webuiHandler())
	defer web.Close()
	for _, query := range []string{"", "view=archived"} {
		t.Run(query, func(t *testing.T) {
			response, err := http.Get(web.URL + "/?" + query)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			if response.StatusCode != http.StatusOK || response.Request.URL.Path != "/function/tasks/" {
				t.Fatalf("home loaded status=%d path=%q; want full tasks document", response.StatusCode, response.Request.URL.Path)
			}
			if got := response.Request.URL.RawQuery; got != query {
				t.Fatalf("navigation query = %q, want %q", got, query)
			}
		})
	}
}
