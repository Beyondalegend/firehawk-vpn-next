package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestDomainValidatorHandlesIPv6AndPorts(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		allowed string
		host    string
		want    int
	}{
		{"example.com", "example.com", http.StatusOK},
		{"example.com", "EXAMPLE.COM:443", http.StatusOK},
		{"example.com", "example.com.", http.StatusOK},
		{"example.com", "evil.example", http.StatusForbidden},
		{"::1", "[::1]", http.StatusOK},
		{"::1", "[::1]:2053", http.StatusOK},
		{"::1", "[2001:db8::1]:2053", http.StatusForbidden},
	}
	for _, tc := range cases {
		r := gin.New()
		r.Use(DomainValidatorMiddleware(tc.allowed))
		r.GET("/", func(c *gin.Context) { c.Status(http.StatusOK) })
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Host = tc.host
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Fatalf("allowed=%q host=%q: got %d want %d", tc.allowed, tc.host, w.Code, tc.want)
		}
	}
}
