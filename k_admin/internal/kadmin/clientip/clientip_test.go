package clientip

import (
	"net"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestResolve(t *testing.T) {
	parser, err := New([]string{"10.0.0.0/8"})
	if err != nil {
		t.Fatalf("new parser: %v", err)
	}
	cases := []struct {
		name       string
		remoteAddr string
		xff        string
		realIP     string
		want       string
	}{
		{"direct", "203.0.113.9:1111", "", "", "203.0.113.9"},
		{"direct-spoofed", "203.0.113.9:1111", "8.8.8.8", "", "203.0.113.9"},
		{"trusted-proxy", "10.0.0.5:1111", "8.8.8.8, 10.0.0.7", "", "8.8.8.8"},
		{"all-trusted", "10.0.0.5:1111", "10.0.0.9, 10.0.0.7", "", "10.0.0.9"},
		{"garbage-header", "10.0.0.5:1111", "not-an-ip", "", "10.0.0.5"},
		{"partial-garbage", "10.0.0.5:1111", "8.8.8.8, nope", "", "10.0.0.5"},
		{"empty-header", "10.0.0.5:1111", " ", "", "10.0.0.5"},
		{"real-ip-only", "10.0.0.5:1111", "", "1.2.3.4", "1.2.3.4"},
		{"real-ip-trusted", "10.0.0.5:1111", "", "10.0.0.8", "10.0.0.5"},
		{"ipv6-client", "10.0.0.5:1111", "2001:db8::1", "", "2001:db8::1"},
		{"ipv6-peer", "[2001:db8::5]:1111", "2001:db8::1", "", "2001:db8::5"},
		{"bare-remote-addr", "203.0.113.9", "8.8.8.8", "", "203.0.113.9"},
		{"invalid-remote-addr", "garbage", "8.8.8.8", "", ""},
		{"empty-remote-addr", "", "", "", ""},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := parser.Resolve(testCase.remoteAddr, testCase.xff, testCase.realIP); got != testCase.want {
				t.Fatalf("Resolve(%q, %q, %q) = %q, want %q",
					testCase.remoteAddr, testCase.xff, testCase.realIP, got, testCase.want)
			}
		})
	}
}

func TestResolveWithoutTrustedProxies(t *testing.T) {
	parser, err := New(nil)
	if err != nil {
		t.Fatalf("new parser: %v", err)
	}
	if parser.Trusted() {
		t.Fatal("empty config must not trust any proxy")
	}
	if got := parser.Resolve("10.0.0.5:1111", "8.8.8.8", "1.2.3.4"); got != "10.0.0.5" {
		t.Fatalf("got %q, want peer address", got)
	}
}

func TestNewRejectsInvalidCIDR(t *testing.T) {
	if _, err := New([]string{"10.0.0.0/8", "not-a-cidr"}); err == nil {
		t.Fatal("expected invalid trusted proxy to fail")
	}
}

func TestNewAcceptsBareIP(t *testing.T) {
	parser, err := New([]string{"127.0.0.1"})
	if err != nil {
		t.Fatalf("new parser: %v", err)
	}
	if !parser.contains(parseIP("127.0.0.1")) {
		t.Fatal("bare IPv4 should be treated as /32")
	}
}

func TestMiddlewareRewritesClientIP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	parser, err := New([]string{"10.0.0.0/8"})
	if err != nil {
		t.Fatalf("new parser: %v", err)
	}
	engine := gin.New()
	// 关闭 Gin 自带的转发头读取，避免它抢先返回可伪造的 XFF。
	engine.ForwardedByClientIP = false
	engine.Use(parser.Middleware())
	engine.GET("/ip", func(c *gin.Context) {
		c.String(200, c.ClientIP()+"|"+c.GetString(ContextKey))
	})

	cases := []struct {
		name       string
		remoteAddr string
		xff        string
		want       string
	}{
		{"direct", "203.0.113.9:1111", "8.8.8.8", "203.0.113.9|203.0.113.9"},
		{"via-trusted-proxy", "10.0.0.5:1111", "8.8.8.8, 10.0.0.7", "8.8.8.8|8.8.8.8"},
		{"garbage-header", "10.0.0.5:1111", "junk", "10.0.0.5|10.0.0.5"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			request := httptest.NewRequest("GET", "/ip", nil)
			request.RemoteAddr = testCase.remoteAddr
			if testCase.xff != "" {
				request.Header.Set("X-Forwarded-For", testCase.xff)
			}
			recorder := httptest.NewRecorder()
			engine.ServeHTTP(recorder, request)
			if recorder.Body.String() != testCase.want {
				t.Fatalf("body = %q, want %q", recorder.Body.String(), testCase.want)
			}
		})
	}
}

func parseIP(value string) net.IP {
	return net.ParseIP(value)
}
