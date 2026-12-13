package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAuthMiddleware(t *testing.T) {
	const token = "test-token"
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	middleware := authMiddleware(token, next)

	tests := []struct {
		name   string
		path   string
		host   string
		origin string
		remote string
		cookie string
		bearer string
		want   int
	}{
		{"static stays public", "/", "127.0.0.1:48090", "", "192.0.2.1:1", "", "", http.StatusNoContent},
		{"api needs token", "/api/projects", "127.0.0.1:48090", "", "192.0.2.1:1", "", "", http.StatusUnauthorized},
		{"wrong cookie", "/api/projects", "127.0.0.1:48090", "", "192.0.2.1:1", "wrong", "", http.StatusUnauthorized},
		{"valid cookie", "/api/projects", "127.0.0.1:48090", "", "192.0.2.1:1", token, "", http.StatusNoContent},
		{"valid bearer", "/api/projects", "127.0.0.1:48090", "", "192.0.2.1:1", "", token, http.StatusNoContent},
		{"rebound host rejected", "/api/projects", "evil.example:48090", "", "127.0.0.1:1", token, "", http.StatusForbidden},
		{"cross origin rejected", "/api/projects", "127.0.0.1:48090", "https://evil.example", "192.0.2.1:1", token, "", http.StatusForbidden},
		{"same origin allowed", "/api/projects", "127.0.0.1:48090", "http://localhost:48090", "192.0.2.1:1", token, "", http.StatusNoContent},
		{"vite proxy trusted on loopback", "/api/projects", "localhost:48090", "http://localhost:5173", "127.0.0.1:5000", "", "", http.StatusNoContent},
		{"vite origin remote still needs token", "/api/projects", "localhost:48090", "http://localhost:5173", "192.0.2.1:1", "", "", http.StatusUnauthorized},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tt.path, nil)
			req.Host = tt.host
			req.RemoteAddr = tt.remote
			if tt.origin != "" {
				req.Header.Set("Origin", tt.origin)
			}
			if tt.cookie != "" {
				req.AddCookie(&http.Cookie{Name: authCookieName, Value: tt.cookie})
			}
			if tt.bearer != "" {
				req.Header.Set("Authorization", "Bearer "+tt.bearer)
			}

			rec := httptest.NewRecorder()
			middleware.ServeHTTP(rec, req)
			if rec.Code != tt.want {
				t.Fatalf("status = %d, want %d", rec.Code, tt.want)
			}
		})
	}
}

func TestAllowedHost(t *testing.T) {
	t.Setenv("STORY_HOST", "")
	t.Setenv("STORY_ALLOWED_HOSTS", "mybox.local, proxy.example")

	for _, host := range []string{
		"localhost:48090",
		"127.0.0.1:48090",
		"[::1]:48090",
		"192.168.1.20:48090",
		"mybox.local:48090",
		"proxy.example",
	} {
		if !allowedHost(host) {
			t.Errorf("allowedHost(%q) = false, want true", host)
		}
	}
	for _, host := range []string{"", "evil.example:48090", "localhost.evil:48090"} {
		if allowedHost(host) {
			t.Errorf("allowedHost(%q) = true, want false", host)
		}
	}
}

func TestIsLoopbackAddr(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:48090", "[::1]:48090", "localhost:48090"} {
		if !isLoopbackAddr(addr) {
			t.Errorf("isLoopbackAddr(%q) = false, want true", addr)
		}
	}
	for _, addr := range []string{"0.0.0.0:48090", "192.168.1.20:48090"} {
		if isLoopbackAddr(addr) {
			t.Errorf("isLoopbackAddr(%q) = true, want false", addr)
		}
	}
}

func TestSecurityHeaders(t *testing.T) {
	rec := httptest.NewRecorder()
	securityHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})).
		ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	for header, want := range map[string]string{
		"X-Content-Type-Options": "nosniff",
		"X-Frame-Options":        "DENY",
		"Referrer-Policy":        "no-referrer",
	} {
		if got := rec.Header().Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}
}
