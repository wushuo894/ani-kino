package plex

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/wushuo894/ani-kino/internal/model"
)

// TestServerResources separates account credentials from owned and shared server credentials.
func TestServerResources(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Plex-Token") != "account" || r.Header.Get("X-Plex-Client-Identifier") != plexClientIdentifier {
			t.Error("resource discovery is missing the account credentials")
		}
		fmt.Fprint(w, `[
			{"name":"Player","clientIdentifier":"player","provides":"client","accessToken":"unused"},
			{"name":"Home","clientIdentifier":"own","provides":"server","owned":true,"accessToken":"home-token","connections":[
				{"uri":"https://relay.example.test","relay":true},
				{"uri":"http://192.0.2.1:32400","local":true},
				{"uri":"https://local.example.test","local":true},
				{"uri":"http://user:pass@example.test"}
			]},
			{"name":"Shared","clientIdentifier":"shared","provides":"server","owned":false,"accessToken":"shared-token","connections":[
				{"uri":"https://shared.example.test"}
			]},
			{"name":"No access","clientIdentifier":"no-access","provides":"server","connections":[{"uri":"https://no-access.example.test"}]}
		]`)
	}))
	defer server.Close()

	got, err := fetchServerResources(context.Background(), server.Client(), server.URL, "account")
	if err != nil || len(got) != 2 {
		t.Fatalf("got %d servers, err=%v", len(got), err)
	}
	if !got[0].Owned || got[0].AccessToken != "home-token" || got[1].Owned || got[1].AccessToken != "shared-token" {
		t.Fatal("server credentials or ownership do not match the discovered servers")
	}
	if want := []string{"https://local.example.test", "http://192.0.2.1:32400", "https://relay.example.test"}; !reflect.DeepEqual(got[0].URLs, want) {
		t.Fatalf("connection order = %v, want %v", got[0].URLs, want)
	}
}

// TestConnectServer falls back after a mismatched identity or a denied library request.
func TestConnectServer(t *testing.T) {
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.URL.Path)
		if r.Header.Get("X-Plex-Token") != "server-token" {
			t.Error("connection did not use the selected server token")
		}
		switch r.URL.Path {
		case "/wrong/":
			fmt.Fprint(w, `{"MediaContainer":{"machineIdentifier":"other"}}`)
		case "/denied/", "/right/":
			fmt.Fprint(w, `{"MediaContainer":{"machineIdentifier":"wanted","friendlyName":"Plex"}}`)
		case "/denied/library/sections":
			w.WriteHeader(http.StatusForbidden)
		case "/right/library/sections":
			fmt.Fprint(w, `{"MediaContainer":{"Directory":[]}}`)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	src := model.MediaSource{URL: server.URL + "/wrong", Token: "old"}
	resource := model.PlexServerResource{ID: "wanted", AccessToken: "server-token",
		URLs: []string{server.URL + "/denied", server.URL + "/wrong", server.URL + "/right"}}
	got, err := NewClient(nil).ConnectServer(context.Background(), src, resource)
	if err != nil || got.URL != server.URL+"/right" || got.UserID != "wanted" || got.Token != "server-token" {
		t.Fatalf("did not select the verified server: %v", err)
	}
	want := []string{"/wrong/", "/denied/", "/denied/library/sections", "/right/", "/right/library/sections"}
	if !reflect.DeepEqual(requests, want) {
		t.Fatalf("requests = %v, want %v", requests, want)
	}
	if src.Token != "old" {
		t.Fatal("verification mutated the draft")
	}
}
