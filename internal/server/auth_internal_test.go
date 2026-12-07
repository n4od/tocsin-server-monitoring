package server

import (
	"net/http/httptest"
	"testing"
)

func TestClientIPTrustsOnlyLocalProxies(t *testing.T) {
	cases := []struct {
		name    string
		remote  string
		headers map[string]string
		want    string
	}{
		{
			name:   "public peer ignores forwarded header",
			remote: "203.0.113.9:443",
			headers: map[string]string{
				"X-Forwarded-For": "198.51.100.7",
				"X-Real-IP":       "198.51.100.8",
			},
			want: "203.0.113.9",
		},
		{
			name:    "loopback proxy uses first forwarded hop",
			remote:  "127.0.0.1:5000",
			headers: map[string]string{"X-Forwarded-For": "198.51.100.7, 127.0.0.1"},
			want:    "198.51.100.7",
		},
		{
			name:    "private proxy falls back to real ip",
			remote:  "172.17.0.2:5000",
			headers: map[string]string{"X-Real-IP": "198.51.100.8"},
			want:    "198.51.100.8",
		},
		{
			name:   "garbage forwarded header is ignored",
			remote: "127.0.0.1:5000",
			headers: map[string]string{
				"X-Forwarded-For": "not-an-ip",
			},
			want: "127.0.0.1",
		},
		{
			name:   "no forwarded header",
			remote: "[::1]:5000",
			want:   "::1",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = tc.remote
			for k, v := range tc.headers {
				r.Header.Set(k, v)
			}
			if got := clientIP(r); got != tc.want {
				t.Fatalf("clientIP = %q, want %q", got, tc.want)
			}
		})
	}
}
