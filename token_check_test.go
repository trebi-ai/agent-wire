package agentwire

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

// toServer sends every request to srv.
type toServer struct{ srv *httptest.Server }

func (t toServer) RoundTrip(r *http.Request) (*http.Response, error) {
	u, _ := url.Parse(t.srv.URL)
	r.URL.Scheme, r.URL.Host = u.Scheme, u.Host
	return http.DefaultTransport.RoundTrip(r)
}

func TestCheckToken(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path != "/v1/models":
			w.WriteHeader(http.StatusNotFound)
		case r.Header.Get("Authorization") == "Bearer sk-ant-oat01-good" && r.Header.Get("anthropic-beta") != "",
			r.Header.Get("x-api-key") == "sk-ant-api03-good":
			w.WriteHeader(http.StatusOK)
		case r.Header.Get("Authorization") == "Bearer sk-ant-oat01-down":
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	t.Cleanup(srv.Close)
	client := &http.Client{Transport: toServer{srv}}
	cases := []struct {
		name, token string
		want        AuthState
		err         bool
	}{
		{"oauth token", "sk-ant-oat01-good", AuthOK, false},
		{"api key", "sk-ant-api03-good", AuthOK, false},
		{"cut token", "sk-ant-oat01-goo", AuthExpired, false},
		{"vendor down", "sk-ant-oat01-down", AuthUnknown, true},
	}
	for _, c := range cases {
		got, err := CheckToken(context.Background(), client, Claude, c.token)
		if got != c.want || (err != nil) != c.err {
			t.Errorf("%s: %s, %v; want %s, error %v", c.name, got, err, c.want, c.err)
		}
	}
	if _, err := CheckToken(context.Background(), client, Codex, "x"); !errors.Is(err, ErrUnsupported) {
		t.Errorf("codex: %v, want ErrUnsupported", err)
	}
}
